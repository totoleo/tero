"""Rebuild all saved source trees and compare the timed library to the Git object IDs."""
from pathlib import Path
import io, json, os, subprocess, sys, tarfile, tempfile

here=Path(__file__).resolve().parent

def verify(origin):
    heads=json.loads((here/"heads.json").read_text())
    variants=json.loads((here/"sources/index.json").read_text())
    planned=set()
    for p in (here/'raw').glob('*/plan.json'):
        planned.update(json.loads(p.read_text())['versions'].split(','))
    if not planned.issubset(variants):
        raise ValueError("Missing source versions "+str(planned-set(variants)))
    with tempfile.TemporaryDirectory() as temp:
        folder=Path(temp)
        os.environ['D']=temp
        from snapshot import files,digest
        subprocess.run([sys.executable,'-B',here/'rebuild.py','--sources',*sorted(variants)],check=True,stdout=subprocess.DEVNULL)
        print('Verified complete source hashes for',len(variants),'variants including',len(planned),'timed builds')
        git_root=folder/'git-src'
        git_root.mkdir()
        def git(*args):
            return subprocess.check_output(['git','-c','core.hooksPath=/dev/null',*args],cwd=git_root)
        git('init','-q')
        git('fetch','--quiet','--no-tags',origin,heads["PR8"])
        git('fetch','--quiet','--no-tags',here/'tero.bundle','refs/heads/*:refs/remotes/lab/*')
        def source(ref):
            with tarfile.open(fileobj=io.BytesIO(git('archive',heads[ref]))) as archive:
                return {f.name:archive.extractfile(f).read() for f in archive if f.isfile()}
        def code(data):
            return {k:v for k,v in data.items() if not k.startswith(("tests/","docs/"))}
        def check(tag,names):
            expected=source(tag)
            lib=code(expected)
            for v in names:
                if v not in variants:raise ValueError(v)
                observed=files(folder/v)
                if code(observed)!=lib:raise ValueError("Source differs from "+heads[tag]+": "+v)
            print("LIB",heads[tag],digest(lib),','.join(names))
        check('PR8',['release8','release8g127','policy8','append8','geometry8'])
        check('perf/tero-eager-rows',['accepted','acceptedg127','policyAccepted','appendAccepted','geometryAccepted','sizeNil','appendNil','size1K','append1K'])
        from harness import inputs as harness, equal
        for a,b in (('legacy6','release8'),('accepted','release8'),('acceptedg127','release8g127'),('policyAccepted','policy8'),
                    ('appendAccepted','append8'),('geometryAccepted','geometry8'),('accepted','acceptedg127')):
            f,hashes=equal(files(folder/a),files(folder/b))
            print("BENCH",a,b,digest(f),'same files' if hashes[0]==hashes[1] else 'only BenchmarkSyntheticMix registration differs',*hashes)
        if 'loopRows' in variants:
            for root in ('accepted','loopFold','loopPacked','loopRows'):
                build=root[0].upper()+root[1:]
                direct=files(folder/root)
                for name,ref in [(root,'accepted'),('long'+build,'longAccepted'),('volume'+build,'geometryAccepted')]:
                    item=files(folder/name)
                    if code(item)!=code(direct) or harness(item)!=harness(files(folder/ref)):
                        raise ValueError((name,'unmatched control'))
                    if variants[name]['overlay']!='std':raise ValueError(name)
            print('PASS stock Go only, same codec within all four encoding strategies, equivalent harness within each set')
        pr6,sha=(here/'raw/legacy6-source.txt').read_text().split()
        early={k:b for k,b in code(files(folder/'legacy6')).items() if not k.startswith('.github/') and not k.endswith('_test.go')}
        if digest(early)!=sha or pr6!='22a872fa53672cd4831e00d3337a4e08354fc36c':
            raise ValueError('PR #6 source mismatch')
        print("LIB",pr6,sha,"legacy6")
        for v,ref in [('accepted','perf/tero-eager-rows'),('geometryAccepted','test/tero-variable-rows')]:
            fileset=files(folder/v)
            for k in ('tests/rpclab_linux_test.go','tests/simlab_linux_test.go'):fileset.pop(k)
            if fileset!=source(ref):raise ValueError('Unmatched candidate tree '+ref)
        from replay_rows import restore
        for label in ('screen','decision'):
            if (here/'raw/controls'/label/'builds.json').is_file():
                restore(folder,label)
        stages=here/'raw/controls/stages/builds.json'
        if stages.exists():
            names=json.loads(stages.read_text())
            tests=source('test/tero-synthetic-only')
            for v,ref in [('test8','PR8'),('safe8','fix/tero-reuse-safety'),('full8','test/tero-variable-rows')]:
                data=source(ref)
                data.update({k:x for k,x in tests.items() if k.startswith(('docs/','tests/'))})
                if digest(data)!=names[v]['source'] or digest(code(data))!=names[v]['library']:
                    raise ValueError((v,'review stage source'))
                for filename in ('simlab_linux_test.go','rpclab_linux_test.go'):
                    data['tests/'+filename]=(here/'bench'/filename).read_bytes()
                if digest(data)!=names[v]['timed'] or digest(harness(data))!=names[v]['harness']:
                    raise ValueError((v,'compiled harness'))
            print('PASS all three measured patch stages match expected Git contents')
        print('PASS identical timed paths after explicit registration check within seven comparisons, Git sources and snapshots')

if __name__=='__main__':
    if len(sys.argv)!=2:raise SystemExit("python3 -B verify_sources.py /path/to/tero")
    verify(str(Path(sys.argv[1]).resolve()))
