"""Reconstruct disposable source directories from verified snapshots after a worker restart."""
import argparse,json,os,subprocess,sys,shutil
from pathlib import Path
from snapshot import d,e,files,digest

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--joined',action='store_true',help='include the two read-only builds if they predate their snapshot')
    a=parser.parse_args()
    d.mkdir(parents=True,exist_ok=True)
    for name in ('tmp','cache','g127-cache','bin'):(d/name).mkdir(exist_ok=True)
    index=json.loads((e/'sources/index.json').read_text())
    missing=[v for v in index if not (d/v).exists()]
    if missing:
        subprocess.run([sys.executable,'-B',e/'rebuild.py','--sources',*missing],check=True)
    for v,md in index.items():
        if digest(files(d/v))!=md['sha256']:raise ValueError(('source drift',v))
    if a.joined:
        for name,parent in [('joinedRead','accepted'),('joinedAppend','appendAccepted')]:
            if not (d/name).exists():shutil.copytree(d/parent,d/name)
            if files(d/name)!=files(d/parent):raise ValueError(name)
    print('Verified',len(index),'variants, restored',len(missing))
if __name__=='__main__':main()
