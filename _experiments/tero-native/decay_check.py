"""Check the standalone and incremental append history patches and their actual library sources."""
import argparse,json,os,subprocess,tempfile
from pathlib import Path
from hashlib import sha256
import empty_review
from encoder_review import checkout,apply,summary
from verify_guard import lab,base,ref,run
from summary import need

branch='perf/tero-append-decay'
candidate='append-adaptive'
increment='append-decay'
meta=lab/'decay-head.json'
bundle=lab/'append-decay.bundle'
def proof():
    saved=json.loads(meta.read_text())
    need(saved['base']==base and saved['parent']==empty_review.proof()[empty_review.branch],meta)
    need(saved['diffs']=={k:sha256((lab/(k+'.patch')).read_bytes()).hexdigest() for k in (candidate,increment)},'patch checksum')
    return saved

def review(repo,pack=False,full=False):
    with tempfile.TemporaryDirectory() as temp:
        wd=Path(temp)
        os.environ.setdefault('D',temp)
        from snapshot import digest
        p=wd/'git'
        checkout(p,repo)
        git=lambda *args:ref(p,*args)
        orig=git('write-tree')
        parent=empty_review.proof()[empty_review.branch]
        if pack:run(repo,'bundle','create',bundle,branch,'^'+parent)
        for b in (empty_review.bundle,bundle):
            git('bundle','verify',b)
            git('fetch','-q','--no-tags',b,'refs/heads/*:refs/remotes/lab/*')
        head=git('rev-parse','refs/remotes/lab/'+branch)
        need(git('rev-parse',head+'^')==parent,head)
        need(git('diff','--name-only',parent,head).splitlines()==['internal/jit/codec/'+k+'.go' for k in
              ('enc_append','enc_append_test','enc_runtime')],'scope')
        def identify():
            code={k:(p/k).read_bytes() for k in git('ls-files').splitlines() if not k.startswith(('docs/','tests/'))}
            return dict(library=digest(code),tree=git('write-tree'))
        first=apply(p,'empty-append')
        tree=apply(p,increment)
        need(tree==git('rev-parse',head+'^{tree}'),'incremental')
        need(apply(p,increment,True)==first and apply(p,'empty-append',True)==orig,'undo')
        need(apply(p,candidate)==tree,'standalone')
        sources={candidate:identify()}
        together=apply(p,'review-ready')
        sources['review-ready']=identify()
        for k in ('performance-guarded','performance-counted'):
            apply(p,k)
            sources[k]=identify()
            need(apply(p,k,True)==together,k)
        apply(p,'review-ready',True)
        need(apply(p,candidate,True)==orig,'revert')
        ready=apply(p,'review-ready')
        need(apply(p,candidate)==together and apply(p,candidate,True)==ready,'both orders')
        for k in ('performance-guarded','performance-counted'):
            prior=apply(p,k)
            need(apply(p,candidate)==sources[k]['tree'] and apply(p,candidate,True)==prior,'restored '+k)
            need(apply(p,k,True)==ready,k)
        need(apply(p,'review-ready',True)==orig,'original')
        result={branch:head,'base':base,'parent':parent,'sources':sources,
                'diffs':{k:sha256((lab/(k+'.patch')).read_bytes()).hexdigest() for k in (candidate,increment)}}
        if pack:meta.write_text(json.dumps(result,indent=2)+'\n')
        need(proof()==result,'decay metadata')
        print('PASS append estimator update',head,tree,'both patch paths, both orders, full reversal')
        if full:
            import decay_study
            for mode in decay_study.modes:
                root=wd/mode
                root.mkdir()
                os.environ['D']=str(root)
                rebuilt=decay_study.prepare(root,mode)
                dest=lab/'raw/controls'/('decay-'+mode)/'builds.json'
                need(rebuilt==json.loads(dest.read_text())['sources'],dest)
                print('PASS',dest.parent.name,'identical sources')

def verify(out,version):
    info=proof()['sources']
    need((out/'version.txt').read_text().split()==[version,base,info[candidate]['tree'],info['review-ready']['tree']],version)
    for k in ('root','tests'):
        lines=(out/(k+'.log')).read_text().splitlines()
        need(any(x.startswith('ok') for x in lines) and not any('FAIL' in x for x in lines),k)
    focused=empty_review.focused+('EmptyHintDecay',)
    summary(out/'unit.log',focused)
    summary(out/'combined.log',focused+('ReuseRejectedStringRows',))
    for k in ('jit','reflect'):
        log=out/(k+'.log')
        summary(log,('APIContract_Backend','APIContract_AppendObjectApacheRead','ApacheContainerInterop','Archetypes_EncodeDecodeParity'))
        need(log.read_text().count('--- PASS: TestApacheContainerInterop/')==17,k)
    if version=='go1.26.12':
        need((out/'vet.log').read_bytes()==b'','vet')
        summary(out/'arm64.log',focused+('ReuseRejectedStringRows',))
    need((out/'passed.txt').read_text()=='OK\n',out)

def check(repo,root,env):
    env={k:v for k,v in env.items() if not k.startswith('TERO_') and k not in ('GOFLAGS','GOROOT')}
    env.update(FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit',GOTOOLCHAIN='local')
    version=subprocess.check_output(['go','env','GOVERSION'],env=env,text=True).strip()
    out=root/version
    if (out/'passed.txt').exists():
        verify(out,version)
        return
    out.mkdir(parents=True,exist_ok=True)
    print('Checking sustained underfill',version,flush=True)
    with tempfile.TemporaryDirectory() as temp:
        p=Path(temp)/'git'
        checkout(p,repo)
        def test(label,cmd,where=p,environment=env):
            log=out/(label+'.log')
            with log.open('w') as f:
                res=subprocess.run(cmd,cwd=where,env=environment,stdout=f,stderr=subprocess.STDOUT)
            if res.returncode:raise RuntimeError((label,log.read_text()[-1700:]))
        flags=['go','test','-mod=readonly','-count=1','-timeout=6m','-gcflags=all=-d=checkptr=2']
        regex='^Test(EmptyHint|AdaptiveMapDirectWriter|MapList|ReuseRejectedStringRows)'
        unit=flags+['-v','-run',regex,'./internal/jit/codec']
        tree=apply(p,candidate)
        need(tree==proof()['sources'][candidate]['tree'],'standalone')
        test('unit',unit)
        test('root',flags+['./...'])
        test('tests',flags+['./...'],p/'tests')
        together=apply(p,'review-ready')
        need(together==proof()['sources']['review-ready']['tree'],'combined')
        (out/'version.txt').write_text(f'{version}\n{base}\n{tree}\n{together}\n')
        test('combined',unit)
        for mode,choice in (('jit','0'),('reflect','1')):
            test(mode,flags+['-v','-run','^Test(APIContract|ApacheContainerInterop|Archetypes_EncodeDecodeParity)','.'],p/'tests',
                 dict(env,FRUGAL_NO_JIT=choice,FRUGAL_CONTRACT_BACKEND=mode))
        if version=='go1.26.12':
            test('vet',['go','vet','-mod=readonly','./internal/jit/codec'])
            arm=dict(env,GOOS='linux',GOARCH='arm64',CGO_ENABLED='0')
            binary=p.parent/'test-arm64'
            test('arm64-build',flags+['-c','-o',binary,'./internal/jit/codec'],p,arm)
            test('arm64',[env.get('QEMU','qemu-aarch64'),binary,'-test.v','-test.run',regex,'-test.timeout=8m'],p,arm)
        ref(p,'diff','--exit-code')
        (out/'passed.txt').write_text('OK\n')
        try:verify(out,version)
        except Exception:
            (out/'passed.txt').unlink()
            raise
        print('PASS stale size history and compatibility',version,flush=True)

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('repo',type=Path)
    parser.add_argument('--pack',action='store_true')
    parser.add_argument('--full',action='store_true')
    parser.add_argument('--test',type=Path)
    a=parser.parse_args()
    review(a.repo.resolve(),a.pack,a.full)
    if a.test:check(a.repo.resolve(),a.test.resolve(),dict(os.environ))
