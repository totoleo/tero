"""Separate the content of an input from the fields recognized by the Go destination."""
from pathlib import Path
import argparse,json,os,shutil,subprocess
from summary import need,read,write
from rightsize import sub
from run import COST
import field_noise,holdout,row_demand,schema_views

lab=Path(__file__).resolve().parent
versions=['release8','revised','countRows','scalarRows']
families=['Plan10','GroupsWide','TenFront','GroupsFront','TenWide','OneI32Wide']
seeds=[352371,363041,381623,399251]
shapes=[k+v.title() for k in families for v in schema_views.views]
def config():
    c=holdout.config()
    c['batch']=800
    for k in families:
        extra=k.endswith('Front')
        base=k.removesuffix('Front')+'Even' if extra else k
        for view in schema_views.views:
            key=k+view.title()
            c['profiles'][key]=dict(c['profiles'][base],view=view)
            if extra:c['profiles'][key]['unknown']='front'
            COST[key]=COST['Plus20' if k=='Plan10' else k.removesuffix('Wide').removesuffix('Front')]
    return c

def scalar(root):
    codec=root/'internal/jit/codec'
    file=codec/'dec_reuse_leaf_rows.go'
    s=sub(file.read_text(),'p.vt.NumField() != 1 || len(p.fields) != 1','len(p.fields) != 1 || !scalarSiblings(p)')
    s=sub(s,'Only consider a single-field root without','Only consider one container and scalars without')
    file.write_text(s+'''
// Only direct value fields can accompany this one container. They cannot
// reach any of the maps or slice backing arrays retained by this request.
func scalarSiblings(p *reusePlan) bool{
    for i:=0;i<p.vt.NumField();i++{
        f:=p.vt.Field(i)
        if f.Anonymous||f.PkgPath!=""{return false}
        if f.Offset==p.fields[0].offset{continue}
        switch f.Type.Kind(){
        case reflect.Bool,reflect.Int8,reflect.Int16,reflect.Int32,reflect.Int64,reflect.Float64,reflect.String:
        default:return false
        }
    }
    return true
}
''')
    # The same type is now eligible. Keep every other check.
    test=codec/'reuse_demand_test.go'
    test.write_text(sub(test.read_text(),'{leafI32Group{}, false}', '{leafI32Group{}, true}'))
    subprocess.run(['gofmt','-w',file,test],check=True)

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    original=holdout.restore(d,lab/'row-guard.patch')
    shutil.copytree(d/'accepted',d/'countRows')
    row_demand.prototype(d/'countRows')
    shutil.copytree(d/'countRows',d/'scalarRows')
    scalar(d/'scalarRows')
    proof={}
    archived=json.loads((lab/'count-proof.json').read_text())
    for name in versions:
        field_noise.install(d/name)
        schema_views.install(d/name)
        tree=files(d/name)
        lib={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
        proof[name]=dict(library=digest(lib),complete=digest(tree),harness=digest(inputs(tree)))
        if name in original:need(proof[name]['library']==original[name]['library'],name)
        if name=='countRows':need(proof[name]['library']==archived[name]['library'],name)
    need(len({v['harness'] for v in proof.values()})==1,'unequal harness')
    need(len({v['library'] for v in proof.values()})==4,'wrong libraries')
    return proof

def check_unit(folder,builds=versions):
    results=[]
    for v in builds:
        log=(folder/(v+'-schemas.log')).read_text()
        need('--- PASS: TestSchemaViews ' in log and 'FAIL' not in log,v)
        lines=[line.split() for line in log.splitlines() if line.startswith('VIEW ')]
        need(len(lines)==16,v)
        for k in ['GroupsWide','TenFront','OneI32Wide','Plan10']:
            group=[r for r in lines if r[1]==k]
            need([r[2] for r in group]==[s.title() for s in schema_views.views],k)
            need(len({tuple(r[3:]) for r in group})==1,k)
        results.append(lines)
    need(all(t==results[0] for t in results),'view differences')
    return sum(int(r[3]) for r in results[0])

def inspect(d,folder,plan,builds=versions):
    cfg=d/'schema-cases.json'
    cfg.write_text(json.dumps(plan['config']))
    for v in builds:
        base=d/v/'tests'
        path=base/'views_test.go'
        shutil.copyfile(lab/'extra/schema_views_test.go',path)
        cmd=['go','test','-mod=readonly','-count=1','-gcflags=all=-d=checkptr=2','-v','-run','^TestSchemaViews$',
            'archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go',path.name]
        with (folder/(v+'-schemas.log')).open('w') as output:
            ret=subprocess.run(cmd,cwd=base,env=dict(os.environ,TERO_MIX_CONFIG=str(cfg)),stdout=output,stderr=subprocess.STDOUT)
        path.unlink()
        ret.check_returncode()
    print('PASS',check_unit(folder,builds),'view cases per build',flush=True)

def pairs(folder,builds=versions,sequence=seeds):
    p,data=read(folder)
    need(p['config']==config() and p['versions'].split(',')==builds and p['ops']==['Reuse','ReuseEdit'],folder)
    if not p['smoke']:
        need(p['profiles'].split(',')==shapes and p['rounds']==6 and p['scale']==3 and list(map(int,p['seeds'].split(',')))==sequence,folder)
    check_unit(folder,builds)
    out=[]
    for f in families:
        if f+'Solo' not in data:continue
        for seed in data[f+'Solo']:
            x=[data[f+v.title()][seed][0]['info'] for v in schema_views.views]
            common=x[0]
            for u in x[1:]:
                for key in common:
                    if key not in ('Encoded','Edited'):need(u[key]==common[key],(f,seed,key))
            nested=sum(common['ByType'].get(k,[0])[0] for k in ('ShortI32','GroupedMaps','TenLists'))
            need(nested==(80 if f=='Plan10' else 800),f)
            for a,delta in zip(x,[0,28,28,125]):
                for k in ('Encoded','Edited'):need(a[k]-common[k]==nested*delta,(f,seed,k,delta))
            out.append(dict(family=f,seed=seed,frames=common['Count'],nested=nested,wire_B=common['Input'],
                digest=common['Digests'][0],**{k+'_B':a['Encoded'] for k,a in zip(schema_views.views,x)}))
    return out

if __name__=='__main__':
    from guard_parts import bench
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out',type=Path)
    parser.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    parser.add_argument('--smoke',action='store_true')
    parser.add_argument('--resume',action='store_true')
    parser.add_argument('--check-only',action='store_true')
    a=parser.parse_args()
    if a.cpu not in os.sched_getaffinity(0):parser.error('invalid CPU')
    if not a.check_only:
        bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,seeds=seeds,shapes=shapes,smoke_count=4,
              config=config,prepare=prepare,inspect=inspect,scale=3)
    matched=pairs(a.out)
    write(a.out/'matches.csv',matched)
    print('PASS',len(matched),'sets of four identical incoming streams')
