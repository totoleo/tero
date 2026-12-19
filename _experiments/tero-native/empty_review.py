"""Prove the optional zero-capacity append patch, its bundle and its compatibility matrix."""
from pathlib import Path
from hashlib import sha256
import argparse,json,os,subprocess,tempfile
from summary import need
from verify_guard import base,lab,ref,run
from encoder_review import checkout,apply,summary

branch='perf/tero-empty-append'
candidate='empty-append'
metadata=lab/'empty-head.json'
patch=lab/(candidate+'.patch')
bundle=lab/(candidate+'.bundle')
focused=('EmptyHintLayout','EmptyHintOutput','EmptyHintBoundaries','EmptyHintConcurrent',
         'AdaptiveMapDirectWriter','MapListCursor')
def proof():
    data=json.loads(metadata.read_text())
    need(data['base']==base and data['diffs']=={candidate:sha256(patch.read_bytes()).hexdigest()},metadata)
    return data

def review(repo,pack=False,full=False):
    with tempfile.TemporaryDirectory() as tmp:
        os.environ.setdefault('D',tmp)
        from snapshot import digest
        p=Path(tmp)/'git'
        checkout(p,repo)
        git=lambda *args:ref(p,*args)
        if pack:
            need(ref(repo,'rev-parse',branch+'^')==base,'PR #8')
            run(repo,'bundle','create',bundle,branch,'^'+base)
        git('bundle','verify',bundle)
        git('fetch','-q','--no-tags',bundle,'refs/heads/*:refs/remotes/lab/*')
        head=git('rev-parse','refs/remotes/lab/'+branch)
        need(git('rev-parse',head+'^')==base,'parent')
        codec='internal/jit/codec/'
        paths=[codec+name+'.go' for name in ('enc_append','enc_append_test','enc_runtime','ir')]
        need(git('diff','--name-only',base,head).splitlines()==paths,'scope')
        def identify():
            files={s:(p/s).read_bytes() for s in git('ls-files').splitlines() if not s.startswith(('tests/','docs/'))}
            return dict(library=digest(files),tree=git('write-tree'))
        before=identify()
        need(before['library']==json.loads((lab/'guard-proof.json').read_text())['release8']['library'],'PR #8 source')
        versions={}
        need(apply(p,candidate)==git('rev-parse',head+'^{tree}'),'commit differs')
        versions[candidate]=identify()
        need(apply(p,candidate,True)==before['tree'],'undo')
        ready=apply(p,'review-ready')
        for k in ['review-ready','performance-guarded','performance-counted']:
            if k!='review-ready':apply(p,k)
            prior=identify()
            apply(p,candidate)
            versions[k]=identify()
            need(apply(p,candidate,True)==prior['tree'],k)
            if k!='review-ready':need(apply(p,k,True)==ready,k)
        need(apply(p,'review-ready',True)==before['tree'],'undo combined')
        apply(p,candidate)
        need(apply(p,'review-ready')==versions['review-ready']['tree'],'order')
        for k in ('performance-guarded','performance-counted'):
            need(apply(p,k)==versions[k]['tree'],'decoder order')
            apply(p,k,True)
        apply(p,'review-ready',True)
        apply(p,candidate,True)
        need(identify()==before,'baseline restored')
        result={branch:head,'base':base,'diffs':{candidate:sha256(patch.read_bytes()).hexdigest()},'sources':versions}
        if pack:metadata.write_text(json.dumps(result,indent=2)+'\n')
        need(proof()==result,'empty manifest')
        print('PASS isolated append',head,versions[candidate]['tree'],'review, two alternatives, reversal')
        if full:
            import cold_append
            for mode in cold_append.modes:
                folder=lab/'raw/controls'/('cold-'+mode)
                with tempfile.TemporaryDirectory() as td:
                    os.environ['D']=td
                    s=cold_append.prepare(Path(td),mode)
                    need(s==json.loads((folder/'builds.json').read_text())['sources'],folder)
                print('PASS',folder.name,'reconstructed three identical builds')

pairs=('guarded','counted')
rowchecks=('ReuseRejectedStringRows','ReuseLeafRowsAlias','ReuseLeafRowsRecovery',
           'ReuseRowsPartial','ReuseRowsRetireShrunkTables','MapListFreshRows')
def verify(out,version):
    trees=proof()['sources']
    need((out/'version.txt').read_text().split()==[version,base,trees[candidate]['tree'],trees['review-ready']['tree']],version)
    for key in ('root','tests'):
        lines=(out/(key+'.log')).read_text().splitlines()
        need(any(x.startswith('ok') for x in lines) and not any('FAIL' in x for x in lines),key)
    summary(out/'unit.log',focused)
    summary(out/'combined.log',focused+('ReuseRejectedStringRows',))
    for mode in ('jit','reflect'):
        log=out/(mode+'.log')
        summary(log,('APIContract_Backend','APIContract_AppendObjectApacheRead','ApacheContainerInterop'))
        need(log.read_text().count('--- PASS: TestApacheContainerInterop/')==17,mode)
    if version=='go1.26.12':
        need((out/'vet.log').read_bytes()==b'','vet')
        summary(out/'arm64.log',focused+('ReuseRejectedStringRows',))
    choices=json.loads((lab/'review-builds.json').read_text())['sources']
    for suffix in pairs:
        extra=('ReuseDemand','ReuseDemandOverlap','ReuseDemandVisitLimit') if suffix=='counted' else ()
        for empty in (False,True):
            label=suffix+('-append' if empty else '')
            tree=trees['performance-'+suffix] if empty else choices[suffix]
            need((out/(label+'.tree')).read_text().strip()==tree['tree'],label)
            tests=rowchecks+extra+(focused if empty else ())
            summary(out/(label+'-codec.log'),tests)
            log=out/(label+'-interop.log')
            summary(log,('APIContract_Backend','APIContract_AppendObjectApacheRead','ApacheContainerInterop','Archetypes_EncodeDecodeParity'))
            need(log.read_text().count('--- PASS: TestApacheContainerInterop/')==17,label)
            if version=='go1.26.12' and empty:
                summary(out/(label+'-arm.log'),tests)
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
    print('Checking append with empty destination',version,flush=True)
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
            test(mode,flags+['-v','-run','^Test(APIContract|ApacheContainerInterop)','.'],p/'tests',
                 dict(env,FRUGAL_NO_JIT=choice,FRUGAL_CONTRACT_BACKEND=mode))
        if version=='go1.26.12':
            test('vet',['go','vet','-mod=readonly','./internal/jit/codec'])
            arm=dict(env,GOOS='linux',GOARCH='arm64',CGO_ENABLED='0')
            binary=p.parent/'test-arm64'
            test('arm64-build',flags+['-c','-o',binary,'./internal/jit/codec'],p,arm)
            test('arm64',[env.get('QEMU','qemu-aarch64'),binary,'-test.v','-test.run',regex,'-test.timeout=8m'],p,arm)
        extended='^Test(EmptyHint|AdaptiveMapDirectWriter|MapList|Reus|LargeString|ShortStrings)'
        choices=json.loads((lab/'review-builds.json').read_text())['sources']
        for suffix in pairs:
            k='performance-'+suffix
            for empty in (True,False):
                label=suffix+('-append' if empty else '')
                if not empty:apply(p,candidate,True)
                tree=apply(p,k)
                want=proof()['sources'][k] if empty else choices[suffix]
                need(tree==want['tree'],label)
                (out/(label+'.tree')).write_text(tree+'\n')
                test(label+'-codec',flags+['-v','-run',extended,'./internal/jit/codec'])
                test(label+'-interop',flags+['-v','-run','^Test(APIContract|ApacheContainerInterop|Archetypes_EncodeDecodeParity)','.'],p/'tests')
                if version=='go1.26.12' and empty:
                    test(label+'-build',flags+['-c','-o',binary,'./internal/jit/codec'],p,arm)
                    test(label+'-arm',[env.get('QEMU','qemu-aarch64'),binary,'-test.v','-test.run',extended,'-test.timeout=8m'],p,arm)
                apply(p,k,True)
                if not empty:apply(p,candidate)
                need(ref(p,'write-tree')==together,'rollback')
        ref(p,'diff','--exit-code')
        (out/'passed.txt').write_text('OK\n')
        try:verify(out,version)
        except Exception:
            (out/'passed.txt').unlink()
            raise
        print('PASS append changes alone and with all fixes',version,flush=True)

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('repo',type=Path)
    parser.add_argument('--pack',action='store_true')
    parser.add_argument('--full',action='store_true')
    parser.add_argument('--test',type=Path)
    a=parser.parse_args()
    review(a.repo.resolve(),a.pack,a.full)
    if a.test:check(a.repo.resolve(),a.test.resolve(),dict(os.environ))
