"""Account for reservoirs left unused on changing inputs without instrumenting timed programs."""
from collections import defaultdict
import argparse, hashlib, json, os, shutil, subprocess, sys, tempfile
from pathlib import Path
from summary import need,write
lab=Path(__file__).resolve().parent
names=['geometryAccepted','admit','proportional']
profiles=[k+m for k in ('Groups','Ten','OneI32') for m in ('Even','Varied','Wide','Skew')]
stats=['calls','maps','unused_maps','slices','unused_slices']
seeds={2089,3769,6151,8779}
def calculate(folder,variants=names,profiles=profiles,seeds=seeds):
    reference={}
    output=[]
    for alias in variants:
        file=folder/(alias+'.log')
        lines=file.read_text().splitlines()
        for case in ('TestAPIContract_Backend','TestRowAccount'):
            need(any(x.startswith('--- PASS: '+case+' ') for x in lines),file)
        need('PASS' in lines,file)
        seen=set()
        counts=defaultdict(lambda:[0]*5)
        for line in lines:
            if not line.startswith('ACCOUNT '):continue
            _,prof,num,changed,trend,*items=line.split()
            dig=items.pop()
            num=int(num)
            ident=(prof,num,changed,trend)
            need(ident not in seen and prof in profiles and num in seeds and changed in ['true','false']
                 and trend in ('drop4','drop','equal','rise','rise4') and len(items)==5,ident)
            seen.add(ident)
            vals=list(map(int,items))
            need(reference.setdefault(ident,(dig,vals[0]))==(dig,vals[0]),ident)
            need(vals[1]>=vals[2]>=0 and vals[3]>=vals[4]>=0 and vals[0]>=0,ident)
            op='ReuseEdit' if changed=='true' else 'Reuse'
            for k in ((prof,op,trend),(prof,op,'total')):
                counts[k]=[a+b for a,b in zip(counts[k],vals)]
        need(len(seen)==len(seeds)*len(profiles)*10,alias)
        for (prof,op,trend),values in sorted(counts.items()):
            if trend=='total':need(values[0]==1600*len(seeds),prof)
            row=dict(version=alias,profile=prof,op=op,transition=trend,**dict(zip(stats,values)))
            for k in ('maps','slices'):
                recovered=row[k]
                used=recovered-row['unused_'+k]
                row['used_'+k]=used
                row['used_'+k+'_pct']=100*used/recovered if recovered else None
            output.append(row)
    return output

def measure(folder,guard=False):
    from snapshot import files,digest
    from rightsize import sub
    d=Path(os.environ['D'])
    folder.mkdir(parents=True,exist_ok=False)
    if guard:
        import holdout
        variants=['accepted','revised']
        spec=holdout.restore(d,lab/'row-guard.patch')
        sources={v:dict(tree=spec[v]['complete']) for v in variants}
    else:
        variants=names
        sources=json.loads((folder.parent/'screen/builds.json').read_text())
    for name in variants:
        with tempfile.TemporaryDirectory() as td:
            repo=Path(td)/'t'
            shutil.copytree(d/name,repo)
            need(digest(files(repo))==sources[name]['tree'],name)
            codec=repo/'internal/jit/codec'
            target=codec/'dec_reuse.go'
            s=target.read_text()
            call='harvestAndZeroRoot(plan, data, stash, len(buf))' if name=='revised' else 'harvestAndZeroRoot(plan, data, stash)'
            s=sub(s,call,call+'\n rowMaps,rowSlices=stash.totalMaps,stash.totalSlices')
            s=sub(s,'\t\tstash.wipe()','\t\trowLost,rowLeft=stash.totalMaps,stash.totalSlices\n stash.wipe()')
            target.write_text(s+'''
// One worker. These counters do not exist in any timed process.
var rowMaps,rowSlices,rowLost,rowLeft int
func RowStats()(int,int,int,int){return rowMaps,rowSlices,rowLost,rowLeft}
''')
            shutil.copy(lab/'extra/row_account_test.go',repo/'tests')
            env=dict(os.environ,TERO_MIX_CONFIG=str(lab/'bench/geometry.json'),TERO_MIX_PROFILES=','.join(profiles),GOMAXPROCS='1')
            cmd=['go','test','-v','-mod=readonly','-count=1','-run','^Test(APIContract_Backend|RowAccount)$',
                 'archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go','row_account_test.go']
            print('instrumented',name,flush=True)
            with (folder/(name+'.log')).open('w') as f:
                subprocess.run(cmd,cwd=repo/'tests',env=env,stdout=f,stderr=subprocess.STDOUT,check=True)
    if guard:(folder/'builds.json').write_text(json.dumps(sources,indent=2)+'\n')
    write(folder/'summary.csv',calculate(folder,variants))
    print('PASS exact counts for all shape transitions')
if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('output',type=Path)
    parser.add_argument('--guard',action='store_true',help='compare the revised code against the original row candidate')
    args=parser.parse_args()
    if args.guard:
        with tempfile.TemporaryDirectory() as temp:
            os.environ['D']=temp
            measure(args.output,True)
    else:measure(args.output)
