"""Diagnostic only. Count successful storage pushes, even when driven by a container header."""
from pathlib import Path
import argparse,json,os,shutil,subprocess,tempfile
import account,row_demand
from summary import need,write,read
from rightsize import sub

lab=Path(__file__).resolve().parent
profiles=[f+suffix for f in row_demand.families[:3] for suffix in ('Even','Tail','Front','Varied','Wide','Skew')]
seeds=row_demand.seeds
versions=row_demand.versions
def calculate(folder,official=lab/'raw/controls/demand'):
    manifest=json.loads((official/'builds.json').read_text())['sources']
    need(json.loads((folder/'sources.json').read_text())==manifest,'different source trees')
    _,frames=read(official)
    for line in (folder/'countRows.log').read_text().splitlines():
        if not line.startswith('ACCOUNT '):continue
        _,prof,seed,edit,transition,*rest=line.split()
        if prof not in frames:continue
        need(frames[prof][int(seed)][0]['info']['Digests']==[rest[-1]],line)
    return account.calculate(folder,versions,profiles,seeds)

def instrument(repo):
    f=repo/'internal/jit/codec/dec_reuse.go'
    s=sub(f.read_text(),'stash = &d.stash','stash = &d.stash\n rowMaps,rowSlices=0,0')
    for k in ('Maps','Slices'):
        old='s.total'+k+'++'
        need(s.count(old)==2,k)
        s=s.replace(old,old+'\n row'+k+'++')
    s=sub(s,'\t\tstash.wipe()','\t\trowLost,rowLeft=stash.totalMaps,stash.totalSlices\n stash.wipe()')
    f.write_text(s+'''
// This diagnostic program is single-threaded and never used for timing.
var rowMaps,rowSlices,rowLost,rowLeft int
func RowStats()(int,int,int,int){return rowMaps,rowSlices,rowLost,rowLeft}
''')
    template=(lab/'extra/row_account_test.go').read_text()
    (repo/'tests/row_account_test.go').write_text(sub(template,'2089, 3769, 6151, 8779',', '.join(map(str,seeds))))

def measure(folder):
    need(not folder.exists(),'use a new folder')
    with tempfile.TemporaryDirectory() as t:
        root=Path(t)
        os.environ['D']=t
        trees=row_demand.prepare(root)
        tmp=root/'output'
        tmp.mkdir()
        (tmp/'sources.json').write_text(json.dumps(trees,indent=2)+'\n')
        cfg=root/'shapes.json'
        cfg.write_text(json.dumps(row_demand.config()))
        for name in versions:
            dest=root/name
            instrument(dest)
            env=dict(os.environ,GOMAXPROCS='1',GOTOOLCHAIN='local',FRUGAL_NO_JIT='0',
                     FRUGAL_CONTRACT_BACKEND='jit',TERO_MIX_CONFIG=str(cfg),TERO_MIX_PROFILES=','.join(profiles))
            cmd=['go','test','-mod=readonly','-count=1','-v','-run','^Test(APIContract_Backend|RowAccount)$',
                 'archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go','row_account_test.go']
            log=tmp/(name+'.log')
            print('counting',name,flush=True)
            with log.open('x') as f:
                rc=subprocess.run(cmd,cwd=dest/'tests',env=env,stdout=f,stderr=subprocess.STDOUT)
            if rc.returncode:print(log.read_text()[-1800:],flush=True)
            rc.check_returncode()
        write(tmp/'summary.csv',calculate(tmp))
        shutil.copytree(tmp,folder)

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    a=p.parse_args()
    measure(a.out)
    print('PASS',len(calculate(a.out)),'counters')

