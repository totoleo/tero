"""Isolate recycling of the decoder from recycling of the output object."""
import argparse, csv, json, os, re, shutil, subprocess, sys, tempfile, time
from pathlib import Path
from hashlib import sha256
from statistics import median
from summary import need,read,write,interval

here=Path(__file__).resolve().parent
libraries={'8':'release8','Full':'accepted'}
studies={
    'destination':('fresh','Fleet,Plus5,Plus20,Groups,Ten,OneI32'),
    'decoder':('worker','Fleet,Plus5,Plus20,Burst,Evolved,Groups'),
}
seeds='1847,3893,5657,8039'
def variants(mode):
    return [who+v for who in ['type',mode] for v in libraries]

def patch(root):
    p=root/'tests/synthetic_mix_test.go'
    data=p.read_text()
    for a,b in [
        ('byType[typ] = &simReuse{frugal.NewReusableDecoder(), f.newV()}', '''if targetPolicy=="worker" && i>0 {
              byType[typ]=&simReuse{out[0].d,f.newV()}
            } else {
              byType[typ] = &simReuse{frugal.NewReusableDecoder(), f.newV()}
            }'''),
        ('n, err = target.d.DecodeObject(raw, target.v)', 'prepareDestination(f,target)\n n, err = target.d.DecodeObject(raw, target.v)'),
        ('n, err := r.d.DecodeObject(f.wire, r.v)', 'prepareDestination(f,r)\n n, err := r.d.DecodeObject(f.wire, r.v)'),
    ]:
        need(data.count(a)==1,a)
        data=data.replace(a,b)
    p.write_text(data)
    subprocess.run(['gofmt','-w',p],check=True)
    shutil.copyfile(here/'extra/target_lifetime_test.go',root/'tests/synthetic_target_test.go')

def calculate(folder):
    results=[]
    builds=json.loads((folder/'builds.json').read_text())
    need(set(builds['trees'])==set(libraries.values()),'sources')
    base,new=builds['trees'].values()
    need(base['harness']==new['harness'] and base['library']!=new['library'],'identical tests')
    for label,src in libraries.items():
        for mode in ('type','worker','fresh'):
            alias=mode+label
            lines=(folder/(alias+'.log')).read_text().splitlines()
            need('PASS' in lines and set(line for line in lines if line.startswith('--- PASS: TestTargetLifetime ')),alias)
            need(any(line.startswith('--- PASS: TestAPIContract_Backend ') for line in lines),alias)
            need(len([line for line in lines if re.fullmatch('TARGET '+mode+r' types=\d+ calls=4000',line)])==1,alias)
            need(builds['binaries'][alias]==builds['trees'][src]['binary'],alias)
    for log in folder.glob('builds-resume-*.json'):
        other=json.loads(log.read_text())
        need(other['original']==builds['original'] and other['toolchain']==builds['toolchain'],log)
        for label,src in libraries.items():
            for k in ('harness','library'):need(builds['trees'][src][k]==other['trees'][src][k],log)
            for alias in ('type','worker','fresh'):
                need(other['binaries'][alias+label]==other['trees'][src]['binary'],log)
    metadata={}
    for exp,(mode,profiles) in studies.items():
        p,samples=read(folder/exp)
        need(p['versions'].split(',')==variants(mode),exp)
        need(p['ops']==['Reuse','ReuseEdit'] and p['rounds']==6 and p['workers']==1,exp)
        if not builds['smoke']:
            need(p['profiles']==profiles and p['seeds']==seeds and p['scale']==8,exp)
        for profile,cohorts in samples.items():
            for seed,(m,obs,_) in cohorts.items():
                k=profile,seed
                need(metadata.setdefault(k,m['info'])==m['info'],k)
            for op in p['ops']:
                details=[]
                for seed,(_,obs,_) in cohorts.items():
                    for j in range(p['rounds']):
                        details.append((seed,*(obs[v,op,j] for v in variants(mode))))
                row=dict(study=exp,profile=profile,op=op,mode=mode,pairs=len(details))
                for who,control,trial in (('type',1,2),('alternate',3,4),('base_change',1,3),('full_change',2,4)):
                    g=[r[control]['wall']/r[trial]['wall'] for r in details]
                    lo,hi=interval(g)
                    per_seed=[median(v for v,r in zip(g,details) if r[0]==s) for s in cohorts]
                    row.update({who+'_gain':median(g),who+'_low':lo,who+'_high':hi,
                                who+'_seed_min':min(per_seed),who+'_seed_max':max(per_seed)})
                changes=[(r[3]['wall']/r[4]['wall'])/(r[1]['wall']/r[2]['wall']) for r in details]
                row['relative']=median(changes)
                row['relative_low'],row['relative_high']=interval(changes)
                for i,label in enumerate(('base','full','alt_base','alt_full'),1):
                    for field,name in [('wall','ns'),('bytes','B'),('alloc','allocs')]:
                        row[label+'_'+name]=median(r[i][field]/r[i]['n'] for r in details)
                    row[label+'_no_gc']=sum(r[i]['gc']==0 for r in details)
                results.append(row)
    return results

def main():
    par=argparse.ArgumentParser(description=__doc__)
    par.add_argument('folder',type=Path)
    par.add_argument('--cpu',type=int)
    par.add_argument('--smoke',action='store_true')
    par.add_argument('--resume',action='store_true')
    args=par.parse_args()
    allowed=sorted(os.sched_getaffinity(0))
    core=allowed[0] if args.cpu is None else args.cpu
    if core not in allowed:par.error('choose a permitted CPU')
    if args.resume:need((args.folder/'builds.json').exists() and not (args.folder/'summary.csv').exists(),args.folder)
    args.folder.mkdir(parents=True,exist_ok=args.resume)
    for key in ('GOFLAGS','GOMEMLIMIT','TERO_SIMLAB','TERO_MIX_SEED','TERO_MIX_CONFIG','TERO_MIX_PROFILES','TERO_SIM_WORKERS'):
        os.environ.pop(key,None)
    os.environ.update(GOTOOLCHAIN='local',FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit')
    def call(*args,**kw):subprocess.run([sys.executable,'-B',*args],check=True,**kw)
    with tempfile.TemporaryDirectory() as tmp:
        os.environ['D']=tmp
        from create import build,d
        from snapshot import files,digest
        from harness import align,inputs
        from compress_records import compress
        call(here/'rebuild.py','--sources',*libraries.values())
        spec=dict(smoke=args.smoke,original=align(d),trees={},binaries={},
                  toolchain=subprocess.check_output(['go','version'],cwd=tmp,text=True).strip())
        (d/'bin').mkdir()
        env=dict(os.environ,TERO_MIX_CONFIG=str(here/'bench/binding.json'))
        for label,name in libraries.items():
            patch(d/name)
            tree=files(d/name)
            code=digest({k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))})
            build(name)
            binary=d/'bin'/(name+'.test')
            spec['trees'][name]=dict(harness=digest(inputs(tree)),library=code,binary=sha256(binary.read_bytes()).hexdigest())
            for mode in ('fresh','worker','type'):
                alias=mode+label
                (d/alias).symlink_to(d/name,target_is_directory=True)
                link=d/'bin'/(alias+'.test')
                link.symlink_to(binary)
                spec['binaries'][alias]=sha256(link.read_bytes()).hexdigest()
                if args.resume and (args.folder/(alias+'.log')).is_file():continue
                with (args.folder/(alias+'.log')).open('w') as f:
                    subprocess.run(['taskset','-c',str(core),link,'-test.run','^Test(APIContract_Backend|TargetLifetime)$','-test.v'],
                                   cwd=d/alias/'tests',env=dict(env,TERO_SIMLAB='1',GOMAXPROCS='1'),stdout=f,stderr=subprocess.STDOUT,check=True)
        def core_spec(obj):
            trees={v:{k:t[k] for k in ('library','harness')} for v,t in obj['trees'].items()}
            return [obj['smoke'],obj['original'],obj['toolchain'],trees]
        stamp=sha256(json.dumps(core_spec(spec),sort_keys=True).encode()).hexdigest()
        proof=args.folder/'builds.json'
        if args.resume:
            original=json.loads(proof.read_text())
            need(core_spec(spec)==core_spec(original),proof)
            if original!=spec:proof=args.folder/f'builds-resume-{time.time_ns()}.json'
        proof.write_text(json.dumps(spec,indent=2)+'\n')
        for topic,(mode,names) in studies.items():
            out=args.folder/topic
            flags=['--resume'] if args.resume and (out/'plan.json').exists() else []
            call(here/'run.py','--identity',stamp,*flags,'--out',out,'--versions',','.join(variants(mode)),'--cpu',str(core),
                 '--profiles','Plus20' if args.smoke else names,'--ops','Reuse,ReuseEdit',
                 '--rounds','6','--seeds','1847' if args.smoke else seeds,'--scale','.12' if args.smoke else '8',
                 '--tail','0',env=env)
            call(here/'summary.py',out)
            compress(out)
    write(args.folder/'summary.csv',calculate(args.folder))
    print('PASS equal inputs, outputs, policy selection and binary identity',flush=True)
if __name__=='__main__':main()
