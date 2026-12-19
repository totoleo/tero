"""Measure post-GC retention when keeping only part of an ordinary decoded object."""
import argparse
import csv
from collections import defaultdict
import json
import os
from summary import open_data
from pathlib import Path
from statistics import median
import tempfile
import shutil
import subprocess

from summary import write, need

LAB=Path(__file__).resolve().parent

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--root",type=Path)
    ap.add_argument("--data",type=Path,default=LAB/"raw/main")
    ap.add_argument("--out",type=Path,default=LAB/"raw/live")
    ap.add_argument("--versions",default="base,c4,c8,c16")
    args=ap.parse_args()
    plan=json.loads((args.data/"plan.json").read_text())
    digests={}
    for seed in plan["seeds"].split(","):
        with open_data(args.data/("Plus5-"+seed+".jsonl")) as f:
            digests[seed]=json.loads(next(f))["info"]["Digests"][0]
    if args.root:
        args.out.mkdir(parents=True)
        rows=[]
        for name in args.versions.split(","):
            with tempfile.TemporaryDirectory() as dirname:
                root=Path(dirname)/name
                shutil.copytree(args.root/name,root)
                shutil.copyfile(LAB/"extra/live_test.go",root/"tests/live_test.go")
                binary=root/"live.test"
                subprocess.run(["go","test","-mod=readonly","-c","-o",binary,"archetypes_test.go",
                    "api_contract_test.go","synthetic_data_test.go","synthetic_mix_test.go","live_test.go"],
                    cwd=root/"tests",check=True)
                for seed in digests:
                    env=dict(os.environ,GOMAXPROCS="1",GOGC="100",FRUGAL_NO_JIT="0",
                              FRUGAL_CONTRACT_BACKEND="jit",TERO_MIX_SEED=seed)
                    run=subprocess.run([binary,"-test.v","-test.run","^Test(APIContract_Backend|SyntheticLive)$"],
                        cwd=root/"tests",env=env,text=True,stdout=subprocess.PIPE,stderr=subprocess.STDOUT)
                    if run.returncode or "--- PASS: TestAPIContract_Backend" not in run.stdout:
                        raise RuntimeError(run.stdout[-1600:])
                    for s in csv.reader(run.stdout.splitlines()):
                        if not s or s[0]!="LIVE":continue
                        _,sd,d,k,mode,n,before,after=s
                        rows.append(dict(version=name,seed=sd,digest=d,fixture=k,keep=mode,
                              count=n,before=before,after=after))
            print("heap",name,flush=True)
        write(args.out/"raw.csv",rows)
    vals=defaultdict(dict)
    with (args.out/"raw.csv").open() as f:
        for r in csv.DictReader(f):
            seed=r["seed"]
            need(digests[seed]==r["digest"],"different input")
            group=vals[r["fixture"],r["keep"],r["version"]]
            need(seed not in group,"duplicate")
            group[seed]=(int(r["after"])-int(r["before"]))/int(r["count"])
    need(len(vals)==13*len(args.versions.split(",")) and all(set(x)==set(digests) for x in vals.values()),"incomplete retention experiment")
    write(args.out/"summary.csv",[dict(fixture=k,keep=m,version=v,median_B=median(s.values()),
        min_B=min(s.values()),max_B=max(s.values())) for (k,m,v),s in sorted(vals.items())])

if __name__=="__main__":main()
