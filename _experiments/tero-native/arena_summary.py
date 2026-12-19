from statistics import median
import csv
from summary import need

def calculate(folder):
    result={}
    for path in sorted(folder.glob('*.log')):
        v,k=path.stem.rsplit('-',1)
        lines=path.read_text().splitlines()
        need('PASS' in lines and any(x.startswith('--- PASS: TestArenaSpikes ') for x in lines),path)
        rows=[r for r in csv.reader(lines) if r and r[0]=='SPIKE']
        need(len(rows)==15,(path,len(rows)))
        for _,period,w,n,grew,shrunk,end,allocated,ns in rows:
            n,g,s,last,b,t=map(int,(n,grew,shrunk,end,allocated,ns))
            need(n>=1024 and g<=n and s<=n,path)
            result.setdefault((v,int(period),int(w)),[]).append((g,s,last,b/n,t/n))
    output=[]
    for (v,p,w),runs in sorted(result.items()):
        need(len(runs)==8,(v,p,w,len(runs)))
        cols=('growths','trims','ending_arena','allocated_B','ns')
        output.append(dict(version=v,period=p,normal_size=w,runs=len(runs),**dict(zip(cols,map(median,zip(*runs))))))
    return output

