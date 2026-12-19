"""Run real JIT binaries against the same generated input, one at a time."""
import argparse
import contextlib
import itertools
import json
import os
from pathlib import Path
import random
import subprocess
import time

LAB = Path(__file__).resolve().parent
# Pass counts for a batch of 1,000. Variants have identical work and order
# within a pair. Long-running workloads do fewer passes.
os.environ.setdefault("TERO_MIX_CONFIG",str(LAB/"bench/synthetic_mix.json"))
OPS = ("Encode","Decode","Reuse","EditWrite","ReuseEdit")
RPC = ("Server","Client")
COST = {
    "Gateway": (110,48,48,24), "Feed": (14,6,5,4), "Batch": (19,7,9,5),
    "Fleet": (30,12,12,7), "Plus1": (30,12,12,7), "Plus5": (24,10,10,6),
    "Plus20": (16,7,7,4), "Nested": (5,3,3,2),
    "Burst": (30,12,12,7), "Evolved": (30,12,12,7),
    **{k:(4,2,2,2) for k in ("Stable","Alternating","Phases","Churn")},
}
for shape in ["Long","Ten","Groups"]:
    for suffix in ["","Stable","Churn","Alternate","Phase"]:
        COST[shape+suffix]=(6,3,3,2)
COST.update(OneI32=(9,4,4,3),SpreadLong=COST["Long"],Short=(36,14,15,9),Matrix=(10,6,6,4),Small=(140,80,80,35))
# Match the number of rows touched in the width sweep.
for name, passes in {'Width1': 140, 'Width4': 37.5, 'Width16': 9.375, 'Width64': 2.344, 'Width128': 1.172, 'Width240': 0.625, 'Width255': 0.588, 'Width256': 0.586, 'Width257': 0.584, 'Width320': 0.469, 'Width512': 0.293, 'Width1024': 0.16, 'Row4': 2.344, 'Row16': 2.344, 'Row64': 2.344, 'Row512': 0.293, 'Row513': 0.292, 'Keys0': 2.344, 'Keys1': 2.344, 'Keys3': 1.995, 'Keys8': 1.143, 'Keys9': 1.053, 'Keys16': 0.679, 'Jitter': 0.968, 'Ragged': 0.721}.items():
    COST[name]=(passes*2,passes,passes,passes*.8)
for key in ('Plus20Burst','Plus20Evolved','Plus20Changed'):
    COST[key]=COST["Plus20"]
COST['GroupEvolved']=COST['Groups']
COST['TenEvolved']=COST['Ten']
for family in ('Fleet','Plus5','Plus20'):
    for rule in ('R0','R25','R50','R75','R100','OnlyNested','OnlyGroups','EscapeNested'):
        COST[family+rule]=COST[family]
for family in ("Groups","Ten","OneI32","Plus5","Plus20"):
    for distribution in ("Even","Varied","Wide","Skew"):
        COST[family+distribution]=COST[family]
SEEDS = (7301,9137,123457,87119)
DEFAULT = "Fleet,Plus5,Plus20,Gateway,Feed,Batch,Plus1,Nested,Burst,Evolved,Stable,Churn,Alternating,Phases"

def emit(file,**row):
    print(json.dumps(row,separators=(",",":")),file=file,flush=True)

class Client:
    def __init__(self,root,version,profile,seed,workers,affinity,rpc=False):
        self.name = version
        self.tail = []
        self.backend = False
        env = dict(os.environ, GOMAXPROCS=str(workers), GOGC="100", FRUGAL_NO_JIT="0",
                   FRUGAL_CONTRACT_BACKEND="jit", TERO_SIMLAB="1",
                   TERO_SIM_WORKERS=str(workers), TERO_MIX_SEED=str(seed),TERO_MIX_PROFILES=profile)
        suffix, test = (".rpc.test","SyntheticRPCLab") if rpc else (".test","SyntheticLab")
        cmd=["taskset","-c",affinity,str(root/"bin"/(version+suffix)),"-test.v",
             "-test.run","^Test(APIContract_Backend|"+test+")$","-test.timeout","60m"]
        self.p = subprocess.Popen(cmd,cwd=root/version/"tests",stdin=subprocess.PIPE,
                                  stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,env=env)
    def get(self,label):
        prefix="SIM "+label+" "
        while True:
            line=self.p.stdout.readline()
            if not line:
                raise RuntimeError(self.name+" stopped before "+label+"\n"+"".join(self.tail))
            if line.startswith("--- PASS: TestAPIContract_Backend "): self.backend=True
            if line.startswith(prefix):
                if not self.backend: raise RuntimeError("backend not verified")
                return json.loads(line[len(prefix):])
            self.tail=(self.tail+[line])[-32:]
    def call(self,label,op,reps):
        self.p.stdin.write(f"{label} {op} {reps}\n")
        self.p.stdin.flush()
        return self.get(label)
    def close(self):
        text,_=self.p.communicate(timeout=60)
        if self.p.returncode!=0 or "PASS" not in text.splitlines():
            raise RuntimeError(self.name+" session failed: "+text[-1600:])
    def cleanup(self):
        if self.p.poll() is None:
            self.p.kill()
            self.p.wait()

def execute(args,profile,seed,si,versions,file):
    with contextlib.ExitStack() as stack:
        clients={}
        meta=None
        for v in versions:
            x=Client(args.root,v,profile,seed,args.workers,args.cpu,args.rpc)
            stack.callback(x.cleanup)
            clients[v]=x
            check=x.get("ready")
            if meta is None: meta=check
            if check!=meta: raise RuntimeError(f"unequal inputs or edited sizes {profile} {seed} {v}")
        emit(file,kind="input",profile=profile,seed=seed,versions=versions,workers=args.workers,
             cpu=args.cpu,info=meta)
        rng=random.Random(seed)
        perm=list(itertools.permutations(versions))
        random.Random(7409).shuffle(perm)
        passes=dict(zip(OPS,COST.get(profile.removeprefix("Varied"),COST["Fleet"])))
        passes["ReuseEdit"]=passes["EditWrite"]
        if args.rpc:
            passes={"Server":max(1,round(passes["Encode"]*.7)),"Client":passes["Decode"]}
        for j in range(args.rounds):
            order=list(args.ops)
            rng.shuffle(order)
            for op in order:
                seq=perm[(si*args.rounds+j+(RPC if args.rpc else OPS).index(op))%len(perm)]
                n=max(1,round(passes[op]*args.scale*1000*args.workers/meta["Count"]))
                for idx,v in enumerate(seq):
                    out=clients[v].call("time",op,n)
                    b={"Encode":meta["Encoded"],"Decode":meta["Input"],"Reuse":meta["Input"],
                       "EditWrite":meta["Input"]+meta["Edited"],"ReuseEdit":meta["Input"]+meta["Edited"],
                       "Server":meta["Encoded"]+meta.get("Request",0),
                       "Client":meta["Input"]+meta.get("Request",0)}[op]
                    if out["wire"]!=b*n or out["n"]!=meta["Count"]*n:
                        raise RuntimeError("incomplete timed work")
                    emit(file,kind="time",profile=profile,seed=seed,round=j,slot=idx,op=op,version=v,**out)
        if args.tail and args.workers==1:
            for op in args.ops:
                for v in perm[(si+OPS.index(op))%len(perm)]:
                    out=clients[v].call("tail",op,args.tail)
                    emit(file,kind="tail",profile=profile,seed=seed,op=op,version=v,**out)
        for client in clients.values():client.close()

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--root",type=Path,default=os.getenv("D"),help="scratch containing builds")
    ap.add_argument("--out",type=Path,required=True)
    ap.add_argument("--workers",type=int,default=1)
    ap.add_argument("--cpu",default=os.getenv("CPU",str(min(os.sched_getaffinity(0)))))
    ap.add_argument("--seeds",default=",".join(map(str,SEEDS)))
    ap.add_argument("--rounds",type=int,default=6)
    ap.add_argument("--tail",type=int,default=16,help="batches in separate latency measurement, 0 disables")
    ap.add_argument("--scale",type=float,default=1.0)
    ap.add_argument("--rpc",action="store_true",help="time paired small request / mixed response, one worker, no tail")
    ap.add_argument("--ops")
    ap.add_argument("--profiles",default=DEFAULT)
    ap.add_argument("--versions",default="base,native",help="comma separated revision aliases")
    ap.add_argument("--resume",action="store_true",help="continue a matching run with a verified build identity")
    ap.add_argument("--identity",help="caller-supplied source and environment digest")
    ap.add_argument("--build-log",type=Path,help="save build metadata before the first batch")
    args=ap.parse_args()
    build_log=vars(args).pop("build_log")
    resume=vars(args).pop("resume")
    identity=vars(args).pop("identity")
    allowed=RPC if args.rpc else OPS
    if args.rpc:
        if args.workers!=1:ap.error("--rpc requires one worker")
        args.tail=0
    args.ops=args.ops.split(",") if args.ops else list(allowed[:4])
    if len(set(args.ops))!=len(args.ops): ap.error("duplicate operation")
    if not args.root or args.rounds<1 or args.tail<0 or args.scale<=0 or args.workers<1 or not set(args.ops)<=set(allowed):
        ap.error("invalid arguments")
    args.root=args.root.resolve()
    if os.getenv("TERO_MIX_CONFIG"): os.environ["TERO_MIX_CONFIG"]=str(Path(os.environ["TERO_MIX_CONFIG"]).resolve())
    cfg=json.loads(Path(os.getenv("TERO_MIX_CONFIG",LAB/"bench/synthetic_mix.json")).read_text())
    seeds=[int(s) for s in args.seeds.split(",")]
    if min(seeds)<1:ap.error("positive seeds required")
    plan=json.loads(json.dumps(dict(vars(args),config=cfg),default=str))
    if identity:plan["identity"]=identity
    plan_file=args.out/"plan.json"
    if resume:
        if not identity or not plan_file.is_file():
            ap.error("resume requires the original plan and a build identity")
        # Rebuild in a fresh temporary directory. Never use an executable
        # path from a saved plan. Keep all measurement parameters identical.
        saved=json.loads(plan_file.read_text())
        if dict(saved,root=plan["root"],out=plan["out"])!=plan:
            ap.error("cannot resume a different plan, source tree or environment")
        from summary import read
        read(args.out,allow_partial=True)
    else:
        args.out.mkdir(parents=True,exist_ok=False)
        if build_log:(args.out/"builds.json").write_bytes(build_log.read_bytes())
        plan_file.write_text(json.dumps(plan,indent=2))
    profiles=args.profiles.split(",")
    if len(set(seeds))!=len(seeds) or len(set(profiles))!=len(profiles):ap.error("duplicate seed or profile")
    for si,seed in enumerate(seeds):
        # Rotate scenario order as well as variant order.
        shift=si%len(profiles)
        order=profiles[shift:]+profiles[:shift]
        if si%2:order.reverse()
        for profile in order:
            if not profile.isidentifier() or profile not in cfg["profiles"]:ap.error("invalid profile "+profile)
            start=time.monotonic()
            versions=args.versions.split(",")
            if not all(v.isidentifier() for v in versions) or len(set(versions))!=len(versions) or not 2<=len(versions)<=4:
                ap.error("provide 2-4 distinct build aliases")
            dst=args.out/f"{profile}-{seed}.jsonl"
            part=dst.with_suffix(".part")
            if resume:
                if dst.is_file() or Path(str(dst)+".gz").is_file():
                    print("keep",seed,profile,flush=True)
                    continue
                if part.is_file():part.rename(dst.with_suffix(".interrupted-"+str(time.time_ns())))
            print("start",seed,profile,*versions,flush=True)
            with part.open("x") as f:
                execute(args,profile,seed,si,versions,f)
            part.rename(dst)
            print("done",seed,profile,round(time.monotonic()-start,1),"s",flush=True)

if __name__=="__main__":
    main()

