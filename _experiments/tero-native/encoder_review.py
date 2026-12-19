"""Reconstruct three optional encoder diffs in a private checkout and verify their test results."""
import argparse,json,os,shutil,subprocess,tempfile
from hashlib import sha256
from pathlib import Path
from verify_guard import base,lab,run,ref
from summary import need

names=('append-width','append-wrappers','list-payload')
paths=('internal/jit/codec/enc_runtime.go',)
tests=('flat_rows_test.go','map_list_payload_test.go')
unit=('FlatRowWires','FlatMapMutation','MapListCursor','MapListPayload','MapListPayloadConcurrency','AdaptiveMapDirectWriter')
width=('WidthConcurrentAppend','WidthHints','WidthStaleHint')
deep=('WidthWrappers',)
codec=Path('internal/jit/codec')
compiler_log='encoder-patches.json'

def checkout(path,repo):
    path.mkdir()
    ref(path,'init','-q')
    ref(path,'fetch','-q','--no-tags',repo,base)
    ref(path,'checkout','-q','--detach',base)

def apply(p,label,reverse=False):
    ref(p,'apply','--index','--whitespace=error',*(['-R'] if reverse else []),lab/(label+'.patch'))
    ref(p,'diff','--cached','--check')
    ref(p,'diff','--exit-code')
    return ref(p,'write-tree')

def review(repo,pack=False,compare=True):
    import wrapper_width,row_payload
    with tempfile.TemporaryDirectory() as tmp:
        wd=Path(tmp)
        p=wd/'git'
        checkout(p,repo)
        genesis=ref(p,'write-tree')
        os.environ.setdefault('D',str(wd))
        from snapshot import digest
        def getfile(label):
            return lab/(label+'.patch')
        def take(label,start,extra):
            ref(p,'add','--',*paths,*[codec/k for k in extra])
            changed=set(ref(p,'diff','--cached','--name-only',start).splitlines())
            need(changed==set(paths)|{str(codec/k) for k in extra},changed)
            ref(p,'diff','--cached','--check')
            patch=run(p,'diff','--cached','--binary',start)
            if pack:getfile(label).write_bytes(patch)
            else:
                # Git versions can produce different hunk context. The exact tree is checked after application.
                need(getfile(label).is_file(),label)
            return ref(p,'write-tree')
        a,b,c=names
        import capacity
        capacity.apply(p)
        band=take(a,genesis,['append_width_test.go'])
        wrapper_width.extend(p)
        wrapped=take(b,band,['deep_width_test.go'])
        need(apply(p,b,True)==band and apply(p,a,True)==genesis,'width rollback')
        file=p/row_payload.loc
        file.write_text(row_payload.change(file.read_text()))
        subprocess.run(['gofmt','-w',file],check=True)
        for k in tests:shutil.copyfile(lab/'extra'/k,p/codec/k)
        writer=take(c,genesis,tests)
        need(apply(p,c,True)==genesis,'writer rollback')
        trees={}
        def library():
            return digest({k:(p/k).read_bytes() for k in ref(p,'ls-files').splitlines() if not k.startswith(('tests/','docs/'))})
        def production():
            data={}
            for k in ref(p,'ls-files').splitlines():
                if k.startswith(('tests/','docs/')) or k.endswith('_test.go'):continue
                data[k]=(p/k).read_bytes()
            return digest(data)
        def equal(tag,folder,variant):
            trees[tag]=dict(tree=ref(p,'write-tree'),production=production(),library=library())
            if not compare:return
            os.environ['D']=str(wd/tag)
            target=Path(os.environ['D'])
            target.mkdir()
            if tag=='list-payload':current=row_payload.prepare(target)
            else:current=wrapper_width.prepare(target,'empty') if tag==b else capacity.prepare(target,'empty')
            log=lab/'raw/controls'/folder/'builds.json'
            saved=json.loads(log.read_text())['sources'][variant]
            need(current[variant]==saved,tag)
            root=target/variant
            need(all((p/k).read_bytes()==(root/k).read_bytes() for k in paths),tag)
            need(production()==digest({str(x.relative_to(root)):x.read_bytes() for x in root.rglob('*') if x.is_file() and
                 not str(x.relative_to(root)).startswith(('tests/','docs/')) and not x.name.endswith('_test.go')}),tag)
            print('PASS production sources identical to',folder,variant)
        need(apply(p,a)==band,'width')
        equal(a,'capacity-empty','bands8')
        need(apply(p,b)==wrapped,'wrapper')
        equal(b,'deep-empty','deep8')
        both=apply(p,c)
        need(apply(p,b,True)!=both and apply(p,a,True)==writer,'commute')
        equal(c,'payload','sharedRows')
        apply(p,a)
        need(apply(p,b)==both,'order')
        for k in (b,a,c):apply(p,k,True)
        need(ref(p,'write-tree')==genesis,'rollback')
        for label in ['review-ready','performance-guarded','performance-counted']:
            if label!='review-ready':apply(p,label)
            else:ready=apply(p,label)
            begin=ref(p,'write-tree')
            for k in names:apply(p,k)
            trees[label]=dict(tree=ref(p,'write-tree'),production=production())
            for k in names[::-1]:apply(p,k,True)
            need(ref(p,'write-tree')==begin,label)
            if label!='review-ready':need(apply(p,label,True)==ready,'undo')
        need(apply(p,'review-ready',True)==genesis,'review rollback')
        saved=dict(base=base,sources=trees,diffs={k:sha256(getfile(k).read_bytes()).hexdigest() for k in names})
        if pack:(lab/compiler_log).write_text(json.dumps(saved,indent=2)+'\n')
        need(saved==json.loads((lab/compiler_log).read_text()),'encoder patch metadata')
        print('PASS both orders and full reversal on PR #8, review patch, both decoder alternatives')

def summary(log,check):
    lines=log.read_text().splitlines()
    need('PASS' in lines and not any('FAIL' in t for t in lines),log)
    for name in check:need(any(t.startswith('--- PASS: Test'+name+' ') for t in lines),(log,name))
    return [t for t in lines if t.startswith(('FLAT ','PAYLOAD '))]

def verify(folder,version):
    saved=json.loads((lab/compiler_log).read_text())
    need((folder/'version.txt').read_text().split()==[version,base,saved['sources']['review-ready']['tree']],folder)
    for k in names:need(saved['diffs'][k]==sha256((lab/(k+'.patch')).read_bytes()).hexdigest(),k)
    ref=summary(folder/'before.log',unit)
    need(len(ref)==2 and any(t.startswith('PAYLOAD 60 ') for t in ref),ref)
    summary(folder/'width.log',width)
    summary(folder/'deep.log',width+deep)
    need(summary(folder/'payload.log',unit)==ref,'isolated write differences')
    need(summary(folder/'all.log',unit+width+deep)==ref,'combined wire differences')
    summary(folder/'interop.log',('APIContract_Backend','APIContract_AppendObjectApacheRead','ApacheContainerInterop'))
    need((folder/'interop.log').read_text().count('--- PASS: TestApacheContainerInterop/')==17,'interop')
    if version=='go1.26.12':
        need((folder/'vet.log').read_text()=='','encoder vet')
        before=summary(folder/'arm64-base.log',unit)
        need(len(before)==2 and before==summary(folder/'arm64.log',unit+width+deep),'arm64 wire differences')
    need((folder/'passed.txt').read_text()=='OK\n',folder)
    return ref

def check(repo,root,env):
    env={k:v for k,v in env.items() if not k.startswith('TERO_') and k not in ('GOFLAGS','GOROOT')}
    env.update(FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit',GOTOOLCHAIN='local')
    version=subprocess.check_output(['go','env','GOVERSION'],env=env,text=True).strip()
    out=root/version
    if (out/'passed.txt').exists():
        verify(out,version)
        return
    out.mkdir(parents=True,exist_ok=True)
    print('Checking encoder patches',version,flush=True)
    with tempfile.TemporaryDirectory() as temp:
        p=Path(temp)/'git'
        checkout(p,repo)
        def test(label,cmd,where=p,environment=env):
            log=out/(label+'.log')
            with log.open('w') as f:
                res=subprocess.run(cmd,cwd=where,env=environment,stdout=f,stderr=subprocess.STDOUT)
            if res.returncode:raise RuntimeError((label,log.read_text()[-1700:]))
        flags=['go','test','-mod=readonly','-count=1','-timeout=6m','-gcflags=all=-d=checkptr=2']
        regex='^Test(Width|FlatRow|FlatMap|AdaptiveMapDirectWriter|MapList)'
        def rununit(label):
            test(label,flags+['-v','-run',regex,'./internal/jit/codec'])
        def arm64(label):
            if version!='go1.26.12':return
            arm=dict(env,GOOS='linux',GOARCH='arm64',CGO_ENABLED='0')
            binary=p.parent/'test-arm64'
            test(label+'-build',flags+['-c','-o',binary,'./internal/jit/codec'],p,arm)
            test(label,[env.get('QEMU','qemu-aarch64'),binary,'-test.v','-test.run',regex,'-test.timeout=8m'],p,arm)
        for k in tests:shutil.copyfile(lab/'extra'/k,p/codec/k)
        rununit('before')
        arm64('arm64-base')
        for k in tests:(p/codec/k).unlink()
        a,b,c=names
        apply(p,a)
        rununit('width')
        apply(p,b)
        rununit('deep')
        for k in (b,a):apply(p,k,True)
        apply(p,c)
        rununit('payload')
        apply(p,'review-ready')
        apply(p,a)
        tree=apply(p,b)
        (out/'version.txt').write_text(f'{version}\n{base}\n{tree}\n')
        rununit('all')
        test('interop',flags+['-v','-run','^Test(APIContract|ApacheContainerInterop)','.'],p/'tests')
        if version=='go1.26.12':test('vet',['go','vet','-mod=readonly','./internal/jit/codec'])
        arm64('arm64')
        ref(p,'diff','--exit-code')
        (out/'passed.txt').write_text('OK\n')
        try:verify(out,version)
        except Exception:
            (out/'passed.txt').unlink()
            raise
        print('PASS separate and combined encoders',version,flush=True)

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('repo',type=Path)
    p.add_argument('--pack',action='store_true')
    p.add_argument('--test',type=Path)
    a=p.parse_args()
    review(a.repo.resolve(),a.pack)
    if a.test:check(a.repo.resolve(),a.test.resolve(),dict(os.environ))
