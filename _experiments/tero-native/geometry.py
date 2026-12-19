"""Create both workload-only builds and verify the equal-volume comparisons."""
import csv,json,os,shutil,subprocess,sys
from pathlib import Path
from summary import read,tables,need,write
e=Path(__file__).resolve().parent

def inputs(folder):
    plan,data=read(folder)
    result=[]
    for k in ("Groups","Ten","OneI32","Plus5","Plus20"):
        base=data[k+"Even"]
        for mode in ("Even","Varied","Wide","Skew"):
            name=k+mode
            for seed,(meta,_,_) in data[name].items():
                expected=base[seed][0]["info"]
                got=meta["info"]
                for key in ("Count","Input","Encoded","ByService","ByType"):
                    need(expected[key]==got[key],(name,seed,key,expected[key],got[key]))
                result.append(dict(profile=name,seed=seed,count=got["Count"],total_bytes=got["Input"],
                                   p50_B=got['InputP50'],p95_B=got['InputP95'],p99_B=got['InputP99'],
                                   edited_bytes=got['Edited']))
    return result

def build_both():
    from create import build,d
    log=e/'raw/geometry-check'
    log.mkdir(exist_ok=True,parents=True)
    for v,src in (('geometry8','release8'),('geometryAccepted','accepted')):
        if not (d/v).exists():
            shutil.copytree(d/src,d/v)
            subprocess.run(['git','apply','--whitespace=error',e/'geometry.patch'],cwd=d/v,check=True)
        build(v)
        check=d/(v+'-check.log')
        need('--- PASS: TestSyntheticGeometry ' in check.read_text(),v)
        shutil.copyfile(check,log/(v+'.log'))

if __name__=='__main__':
    if len(sys.argv)==1:build_both()
    else:
        folder=Path(sys.argv[1])
        rows=inputs(folder)
        write(folder/'volume.csv',rows)
        print('equal-volume comparisons',len(rows))
