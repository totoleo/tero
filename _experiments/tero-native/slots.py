"""Hold decoder count fixed while dispatching full mutable outputs by wire length."""
from pathlib import Path
import argparse,json,os,shutil,subprocess,sys,tempfile
from hashlib import sha256
from statistics import median
from summary import read,write,need

lab=Path(__file__).resolve().parent
profiles='GroupsWide,TenWide,OneI32Varied,OneI32Wide,Plus20Wide,Plus20Skew,Plus20Varied,GroupsEven,Plus20Even'
versions=['single8','singleFull','bands8','bandsFull']
def patch(repo):
    from rightsize import sub
    source=repo/'tests/synthetic_mix_test.go'
    s=source.read_text()
    s=sub(s,'type simReuse struct {','type simReuse struct {\n hold [6]any')
    s=sub(s,'&simReuse{frugal.NewReusableDecoder(), f.newV()}','&simReuse{d:frugal.NewReusableDecoder(),v:f.newV()}')
    s=sub(s,'n, err = target.d.DecodeObject(raw, target.v)','chooseBySize(f,target)\n n, err = target.d.DecodeObject(raw, target.v)')
    s=sub(s,'n, err := r.d.DecodeObject(f.wire, r.v)','chooseBySize(f,r)\n n, err := r.d.DecodeObject(f.wire, r.v)')
    source.write_text(s)
    subprocess.run(['gofmt','-w',source],check=True)
    shutil.copyfile(lab/'extra/target_bands_test.go',repo/'tests/synthetic_target_bands_test.go')

def calculate(folder):
    spec=json.loads((folder/'builds.json').read_text())
    p,samples=read(folder)
    need(p['versions'].split(',')==versions and p['ops']==['Reuse','ReuseEdit'],'slot combinations')
    if not spec['smoke']:
        need(p['profiles']==profiles and p['rounds']==6 and p['seeds']=='2389,4073,5741,8389' and p['scale']==6,folder)
    before,after=spec['trees'].values()
    need(before['harness']==after['harness'] and before['library']!=after['library'],folder)
    logs={}
    for v in versions:
        tree='release8' if v.endswith('8') else 'accepted'
        need(spec['binaries'][v]==spec['trees'][tree]['binary'],v)
        lines=(folder/(v+'.log')).read_text().splitlines()
        for case in ('TestAPIContract_Backend','TestTargetBands'):
            need(any(s.startswith('--- PASS: '+case+' ') for s in lines),v)
        need('PASS' in lines,v)
        seen=set()
        for line in lines:
            if not line.startswith('BANDS '):continue
            _,name,seed,flag,dec,targets,size,digest=line.split()
            key=name,int(seed)
            need(key not in seen and name in samples and key[1] in (2389,5741,8389),line)
            seen.add(key)
            if key[1] in samples[name]:need(samples[name][key[1]][0]['info']['Digests']==[digest],line)
            need(flag==str(v.startswith('bands')).lower() and 0<int(dec)<=int(targets)<=6*int(dec),line)
            if not v.startswith('bands'):need(dec==targets,line)
            logs[v,name,int(seed)]=(int(dec),int(targets),int(size),digest)
        need(len(seen)==len(samples)*3,v)
    rows=[]
    for name in samples:
        for seed in (2389,5741,8389):
            same=[logs[v,name,seed] for v in versions]
            need(len({(n,dig) for n,k,b,dig in same})==1 and same[2][1]==same[3][1],(name,seed))
        for v in versions:
            tests=[logs[v,name,s] for s in (2389,5741,8389)]
            rows.append(dict(profile=name,version=v,decoders=median(t[0] for t in tests),
                targets=median(t[1] for t in tests),bytes_per_worker=median(t[2] for t in tests),
                min_B=min(t[2] for t in tests),max_B=max(t[2] for t in tests)))
    return rows

def main():
    arg=argparse.ArgumentParser(description=__doc__)
    arg.add_argument('output',type=Path)
    arg.add_argument('--smoke',action='store_true')
    arg.add_argument('--cpu',type=int)
    a=arg.parse_args()
    if a.output.exists():arg.error('use a fresh directory')
    allowed=sorted(os.sched_getaffinity(0))
    core=allowed[0] if a.cpu is None else a.cpu
    if core not in allowed:arg.error('choose an allowed CPU')
    for k in ('GOFLAGS','GOMEMLIMIT','TERO_MIX_CONFIG','TERO_SIMLAB','TERO_MIX_PROFILES','TERO_MIX_SEED','TERO_SIM_WORKERS'):
        os.environ.pop(k,None)
    os.environ.update(GOTOOLCHAIN='local',FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit')
    def call(*argv,**kw):subprocess.run([sys.executable,'-B',*argv],check=True,**kw)
    with tempfile.TemporaryDirectory() as tmp:
        os.environ['D']=tmp
        from create import build,d
        from harness import align,inputs
        from snapshot import digest,files
        from compress_records import compress
        call(lab/'rebuild.py','--sources','release8','accepted')
        spec=dict(smoke=a.smoke,original=align(d),trees={},binaries={},toolchain=subprocess.check_output(['go','version'],text=True,cwd=d).strip())
        (d/'bin').mkdir()
        names='Plus20Wide' if a.smoke else profiles
        env=dict(os.environ,TERO_MIX_CONFIG=str(lab/'bench/geometry.json'))
        for label,name in [('8','release8'),('Full','accepted')]:
            subprocess.run(['git','apply','--whitespace=error',lab/'geometry.patch'],cwd=d/name,check=True)
            patch(d/name)
            tree=files(d/name)
            build(name)
            binfile=d/'bin'/(name+'.test')
            spec['trees'][name]=dict(harness=digest(inputs(tree)),binary=sha256(binfile.read_bytes()).hexdigest(),
                 library=digest({k:v for k,v in tree.items() if not k.startswith(('tests/','docs/'))}))
            for mode in ['single','bands']:
                alias=mode+label
                (d/alias).symlink_to(d/name,target_is_directory=True)
                link=d/'bin'/(alias+'.test')
                link.symlink_to(binfile)
                spec['binaries'][alias]=sha256(link.read_bytes()).hexdigest()
                print('checking slots',alias,flush=True)
                log=d/(alias+'.log')
                with log.open('w') as f:
                    ret=subprocess.run(['taskset','-c',str(core),link,'-test.v','-test.run','^Test(APIContract_Backend|TargetBands)$'],
                            env=dict(env,TERO_MIX_PROFILES=names,TERO_SIMLAB='1',GOMAXPROCS='1',GOGC='100'),cwd=d/alias/'tests',
                            stdout=f,stderr=subprocess.STDOUT)
                if ret.returncode:print(log.read_text()[-2000:],flush=True)
                ret.check_returncode()
        # Save verification data outside the timed tree until the runner creates it.
        call(lab/'run.py','--out',a.output,'--cpu',str(core),'--versions',','.join(versions),'--profiles',names,
             '--ops','Reuse,ReuseEdit','--tail','0','--seeds','2389' if a.smoke else '2389,4073,5741,8389',
             '--scale','.2' if a.smoke else '6','--rounds','2' if a.smoke else '6',env=env)
        (a.output/'builds.json').write_text(json.dumps(spec,indent=2)+'\n')
        for v in versions:shutil.copyfile(d/(v+'.log'),a.output/(v+'.log'))
        call(lab/'summary.py',a.output)
        compress(a.output)
    write(a.output/'heap.csv',calculate(a.output))
    print("PASS identical inputs, binaries and independent warm-heap trials",flush=True)
if __name__=='__main__':main()
