"""Check all recorded pairs and recompute the analysis with Python 3.9+."""
import argparse
import csv
import gzip
import itertools
import json
import math
from collections import defaultdict
from pathlib import Path
from statistics import median


def interval(values):
    # Distribution-free interval for the median under independent pairs.
    n = len(values)
    candidates = [i for i in range(n//2)
                  if 2*sum(math.comb(n,j) for j in range(i+1))/2**n <= .05]
    if not candidates:
        return None,None
    v=sorted(values)
    k=max(candidates)
    return v[k],v[-k-1]


def write(path, rows):
    if not rows:
        return
    with path.open("w",newline="") as f:
        w=csv.DictWriter(f,fieldnames=list(rows[0]))
        w.writeheader()
        for row in rows:
            w.writerow({k:round(v,6) if isinstance(v,float) else v for k,v in row.items()})


def need(test,reason):
    if not test:
        raise ValueError(reason)


def open_data(path):
    if path.exists():
        return path.open(encoding='utf-8')
    return gzip.open(str(path)+'.gz','rt',encoding='utf-8')

def read(root,allow_partial=False):
    plan=json.loads((root/"plan.json").read_text())
    seeds=list(map(int,plan["seeds"].split(",")))
    profiles=plan["profiles"].split(",")
    data=defaultdict(dict)
    for p in profiles:
        for seed in seeds:
            file=root/f"{p}-{seed}.jsonl"
            if allow_partial and not file.exists() and not Path(str(file)+".gz").exists():
                continue
            with open_data(file) as source:
                meta,*points=[json.loads(line) for line in source]
            info=meta["info"]
            versions=meta["versions"]
            need(meta["profile"]==p and meta["seed"]==seed and meta["kind"]=="input",str(file))
            need(len(info["Digests"])==plan["workers"] and all(len(h)==64 for h in info["Digests"]),str(file))
            need(info["Count"]==plan["config"]["batch"]*plan["workers"],str(file))
            if plan.get("rpc"):
                need(info["Request"]>0 and len(info["RequestHash"])==64,str(file))
            for key in ("ByType","ByService"):
                need([sum(x) for x in zip(*info[key].values())]==[info["Count"],info["Input"]],str(file))
            observed={}
            tail={}
            for r in points:
                op=r["op"]
                v=r["version"]
                need(r["profile"]==p and r["seed"]==seed and op in plan["ops"] and v in versions,str(file))
                if r["kind"]=="time":
                    key=(v,op,r["round"])
                    need(key not in observed and min(r["n"],r["cpu"],r["wall"])>0 and r["full"]>=r["cpu"],str(file))
                    per={"Encode":info["Encoded"],"Decode":info["Input"],"Reuse":info["Input"],
                         "EditWrite":info["Input"]+info["Edited"],"ReuseEdit":info["Input"]+info["Edited"],
                         "Server":info["Encoded"]+info.get("Request",0),
                         "Client":info["Input"]+info.get("Request",0)}[op]
                    need(r["n"]%info["Count"]==0 and r["wire"]*info["Count"]==r["n"]*per,str(file))
                    observed[key]=r
                elif r["kind"]=="tail":
                    need((v,op) not in tail and r["n"]==plan["tail"]*info["Count"] and
                         r["p50"]<=r["p95"]<=r["p99"]<=r["p999"],str(file))
                    need(sum(r["byType"].values())==sum(r["byService"].values()),str(file))
                    tail[v,op]=r
                else: raise ValueError(str(file))
            for op in plan["ops"]:
                for j in range(plan["rounds"]):
                    rows=[observed[v,op,j] for v in versions]
                    need(sorted(r["slot"] for r in rows)==list(range(len(versions))) and
                         len(set(r["n"] for r in rows))==1,str(file))
            need(len(observed)==len(versions)*len(plan["ops"])*plan["rounds"],str(file))
            need(len(tail)==(len(versions)*len(plan["ops"]) if plan["workers"]==1 and plan["tail"] else 0),str(file))
            data[p][seed]=meta,observed,tail
    return plan,data


def tables(plan,data):
    profiles=[];batches=[];shares=[];stats=[];gains=[]
    for p,experiments in data.items():
        ms=[m["info"] for m,t,h in experiments.values()]
        vs=next(iter(experiments.values()))[0]["versions"]
        need(all(m["versions"]==vs for m,t,h in experiments.values()),p)
        median_field=lambda key:median(m[key] for m in ms)
        profiles.append(dict(profile=p,seeds=len(ms),count=median_field("Count"),
                             input_B=median_field("Input"),encoded_B=median_field("Encoded"),
                             edited_B=median_field("Edited"),evolved=median_field("Evolved"),
                             mean_B=median(m["Input"]/m["Count"] for m in ms),
                             p50_B=median_field("InputP50"),p95_B=median_field("InputP95"),p99_B=median_field("InputP99")))
        if plan.get("rpc"):
            profiles[-1]["request_B"]=median_field("Request")
        for seed,(m,t,h) in experiments.items():
            info=m["info"]
            for typ,count in info["ByType"].items():
                batches.append(dict(profile=p,seed=seed,fixture=typ,n=count[0],input_B=count[1],
                                    digests="|".join(info["Digests"])))
        for op in plan["ops"]:
            allrows={v:{(seed,j):obs[v,op,j] for seed,(_,obs,_) in experiments.items()
                        for j in range(plan["rounds"])} for v in vs}
            tails={v:[h[v,op] for m,t,h in experiments.values() if h] for v in vs}
            for v in vs:
                items=list(allrows[v].values())
                def per(key):
                    return median(r[key]/r["n"] for r in items)
                def latency(key):
                    return median(r[key] for r in tails[v]) if tails[v] else None
                stats.append(dict(profile=p,op=op,version=v,pairs=len(items),cpu_ns=per("cpu"),
                                  wall_ns=per("wall"),cpu_gc_ns=per("full"),B=per("bytes"),allocs=per("alloc"),
                                  msg_s=median(1e9*r["n"]/r["wall"] for r in items),
                                  MB_s=median(1e3*r["wire"]/r["wall"] for r in items),
                                  gc_1000=1000*per("gc"),latency_n=sum(r["n"] for r in tails[v]),
                                  p50_ns=latency("p50"),p95_ns=latency("p95"),p99_ns=latency("p99"),p999_ns=latency("p999")))
                if not tails[v]:continue
                for level in ["Type","Service"]:
                    key="By"+level
                    for name in sorted(ms[0][key]):
                        counts=[m[key][name] for m in ms]
                        wall=[r["by"+level] for r in tails[v]]
                        shares.append(dict(profile=p,op=op,version=v,level=level,name=name,
                          request_pct=100*sum(x[0] for x in counts)/sum(m["Count"] for m in ms),
                          input_pct=100*sum(x[1] for x in counts)/sum(m["Input"] for m in ms),
                          timed_pct=median(100*x[name]/sum(x.values()) for x in wall)))
            for a,b in itertools.combinations(vs,2):
                old,new=allrows[a],allrows[b]
                def ratios(key):
                    return {i:old[i][key]/new[i][key] for i in old}
                cpu=ratios("cpu")
                wall=ratios("wall")
                wall_lo,wall_hi=interval(wall.values())
                wall_seeds=[median(x for (s,j),x in wall.items() if s==k) for k in experiments]
                lo,hi=interval(cpu.values())
                seeds=[median(x for (s,j),x in cpu.items() if s==k) for k in experiments]
                gains.append(dict(profile=p,op=op,base=a,candidate=b,pairs=len(cpu),gain=median(cpu.values()),
                                  low=lo,high=hi,wins=sum(x>1 for x in cpu.values()),
                                  seed_wins=sum(s>1 for s in seeds),seeds=len(seeds),
                                  seed_min=min(seeds),seed_max=max(seeds),
                                  wall_gain=median(wall.values()),wall_low=wall_lo,wall_high=wall_hi,
                                  wall_wins=sum(x>1 for x in wall.values()),
                                  wall_seed_wins=sum(x>1 for x in wall_seeds),
                                  wall_seed_min=min(wall_seeds),wall_seed_max=max(wall_seeds),
                                  gc_gain=median(ratios("full").values()),
                                  p99_gain=median(x["p99"]/y["p99"] for x,y in zip(tails[a],tails[b])) if tails[a] else None))
    return dict(profiles=profiles,inputs=batches,costs=shares,stats=stats,gains=gains)


if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("directory",type=Path)
    parser.add_argument("--out",type=Path)
    parser.add_argument("--partial",action="store_true")
    args=parser.parse_args()
    out=args.out or args.directory
    out.mkdir(exist_ok=True,parents=True)
    plan,data=read(args.directory,args.partial)
    reports=tables(plan,data)
    for key,rows in reports.items():write(out/(key+".csv"),rows)
    print("Checked",sum(len(m) for m in data.values()),"batches,",len(reports["gains"]),"comparisons.")
    for x in reports["gains"]:
        first,*_,last=plan['versions'].split(',')
        if x["candidate"]==last and x["base"]==first:
            print(x["profile"],x["op"],first,"->",last,"wall",round(x["wall_gain"],3),x["wall_wins"],"/",x["pairs"])
