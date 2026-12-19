"""Check the independent shrink guard and its benchmark builds using a checkout with the PR #8 history."""
from hashlib import sha256
from pathlib import Path
import argparse,io,json,os,subprocess,tarfile,tempfile
from summary import need

lab=Path(__file__).resolve().parent
branch='perf/tero-row-guard'
heads=json.loads((lab/'heads.json').read_text())
base=heads['PR8']
old=heads['test/tero-variable-rows']

def run(repo,*args):
    return subprocess.check_output(['git','-c','core.hooksPath=/dev/null',*args],cwd=repo)
def ref(repo,*args):
    return run(repo,*args).decode().strip()

def check(repo,pack=False,full=False):
    with tempfile.TemporaryDirectory() as temp:
        wd=Path(temp)
        checkout=wd/'git'
        checkout.mkdir()
        git=lambda *args:ref(checkout,*args)
        git('init','-q')
        git('fetch','-q','--no-tags',repo,base)
        git('checkout','-q','--detach',base)
        for archive in ['tero.bundle','row-guard.bundle']:
            if pack and archive=='row-guard.bundle':
                rev=ref(repo,'rev-parse',branch)
                need(ref(repo,'rev-parse',rev+'^')==old,'unexpected guard parent')
                (lab/'guard-head.json').write_text(json.dumps({branch:rev},indent=2)+'\n')
                run(repo,'bundle','create',lab/archive,branch,'^'+old)
            git('bundle','verify',lab/archive)
            git('fetch','-q','--no-tags',lab/archive,'refs/heads/*:refs/remotes/lab/*')
        new=json.loads((lab/'guard-head.json').read_text())[branch]
        need(git('rev-parse','refs/remotes/lab/'+branch)==new and git('rev-parse',new+'^')==old,new)
        expected=['internal/jit/codec/'+name+'.go' for name in ('dec_reuse','dec_reuse_leaf_rows','dec_runtime','reuse_rows_test')]
        need(git('diff','--name-only',old,new).splitlines()==expected,'guard scope changed')
        prod=[n for n in git('diff','--name-only',base,new).splitlines() if not n.endswith('_test.go') and not n.startswith(('docs/','tests/'))]
        need(sorted(prod)==sorted(expected[:3]+['internal/jit/codec/dec_reuse_rows.go']),prod)
        print('PASS guard ref, ancestry and four-file production boundary',new)
        def apply(name,reverse=False):
            args=['apply','--index','--whitespace=error']
            if reverse:args.append('--reverse')
            git(*args,lab/name)
            git('diff','--cached','--check')
            git('diff','--exit-code')
            return git('write-tree')
        parent=apply('review-first.patch')
        if pack:
            for name,src in [('guarded.patch',base),('performance-guarded.patch',parent),('row-guard.patch',old)]:
                (lab/name).write_bytes(run(checkout,'diff','--binary',src,new))
        target=git('rev-parse',new+'^{tree}')
        need(apply('performance-guarded.patch')==target,'combined guard application')
        need(apply('performance-guarded.patch',True)==parent,'combined guard rollback')
        need(apply('performance-after.patch')==git('rev-parse',old+'^{tree}'),'original performance application')
        need(apply('row-guard.patch')==target,'incremental patch')
        need(apply('row-guard.patch',True)==git('rev-parse',old+'^{tree}'),'incremental rollback')
        need(apply('performance-after.patch',True)==parent,'original version rollback')
        need(apply('review-first.patch',True)==git('rev-parse',base+'^{tree}'),'baseline rollback')
        need(apply('guarded.patch')==target,'standalone guard application')
        need(apply('guarded.patch',True)==git('rev-parse',base+'^{tree}'),'standalone rollback')
        print('PASS forward and reverse application, staged trees match',parent,target)
        work=wd/'rebuilt'
        work.mkdir()
        os.environ['D']=str(work)
        import holdout
        from snapshot import files
        patch=lab/'row-guard.patch'
        spec=holdout.restore(work,patch)
        for name,rev in zip(holdout.refs,[base,old,new]):
            with tarfile.open(fileobj=io.BytesIO(run(checkout,'archive',rev))) as archive:
                direct={x.name:archive.extractfile(x).read() for x in archive if x.isfile()}
            built=files(work/name)
            if name=='release8':
                lib=lambda data:{k:v for k,v in data.items() if not k.startswith(('tests/','docs/'))}
                need(lib(built)==lib(direct),name)
            else:
                for n in ('simlab_linux_test.go','rpclab_linux_test.go'):
                    direct['tests/'+n]=(lab/'bench'/n).read_bytes()
                need(built==direct,(name,sorted(k for k in set(direct)|set(built) if direct.get(k)!=built.get(k))))
            print('LIB',rev,spec[name]['library'],name)
        proof={name:dict(commit=rev,library=spec[name]['library']) for name,rev in zip(holdout.refs,[base,old,new])}
        if pack:(lab/'guard-proof.json').write_text(json.dumps(proof,indent=2)+'\n')
        need(json.loads((lab/'guard-proof.json').read_text())==proof,'library manifest')
        parts=lab/'raw/controls/guardparts/builds.json'
        if full or parts.exists():
            import guard_parts
            split_at=wd/'parts'
            split_at.mkdir()
            os.environ['D']=str(split_at)
            split=guard_parts.split(split_at)
            observed=json.loads(parts.read_text())
            need(split==observed['sources'] and observed['compiler']=='go version go1.26.12 linux/amd64','factor check')
            print('PASS independent row and struct response components, identical harness')
        items=lab/'raw/controls/items/builds.json'
        if full or items.exists():
            import item_batch
            temp=wd/'items'
            temp.mkdir()
            os.environ['D']=str(temp)
            compared=item_batch.prepare(temp)
            stored=json.loads(items.read_text())
            need(compared==stored['sources'] and stored['compiler']=='go version go1.26.12 linux/amd64','struct row')
            print('PASS verified list-element programs and unchanged harness')
        signal=lab/'raw/controls/signal/builds.json'
        if full or signal.exists():
            import signal_rows
            directory=wd/'signal'
            directory.mkdir()
            os.environ['D']=str(directory)
            proof=signal_rows.prepare(directory)
            saved=json.loads(signal.read_text())
            need(proof==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64','header preview')
            print('PASS extra-field challenge and bounded header preview')
        demand=lab/'raw/controls/demand/builds.json'
        if full or demand.exists():
            import row_demand
            directory=wd/'demand'
            directory.mkdir()
            os.environ['D']=str(directory)
            proof=row_demand.prepare(directory)
            saved=json.loads(demand.read_text())
            need(proof==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64','container budgets')
            same=json.loads(signal.read_text())['sources']
            for name in ('revised','peekRows'):
                need(proof[name]['library']==same[name]['library'],name)
            print('PASS equal-order inputs and four row budgets')
        for version,compiler in (('go126','1.26.12'),('go127','1.27.5')):
            path=lab/'raw/replication'/version/'builds.json'
            if not path.exists():continue
            import replication
            temp=wd/('replication-'+version)
            temp.mkdir()
            os.environ['D']=str(temp)
            tested=replication.prepare(temp)
            saved=json.loads(path.read_text())
            need(tested==saved['sources'] and saved['compiler']==f'go version go{compiler} linux/amd64',version)
            print('PASS independent input builds',version)
        for study in ('route','routejoin'):
            route_data=lab/'raw/controls'/study/'builds.json'
            if not route_data.exists():continue
            import route
            temp=wd/study
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(route_data.read_text())
            need(route.prepare(temp,study=='routejoin')==saved['sources'] and
                 saved['compiler']=='go version go1.26.12 linux/amd64',study)
            print('PASS routing and immutable libraries',study)
        order_build=lab/'raw/controls/listorder/builds.json'
        if order_build.exists():
            import list_order
            temp=wd/'listorder'
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(order_build.read_text())
            need(list_order.prepare(temp)==saved['sources'] and
                 saved['compiler']=='go version go1.26.12 linux/amd64','list transition order')
            print('PASS same sequences and list targets')
        cleanup=lab/'raw/controls/cleanup/builds.json'
        if cleanup.exists():
            import list_cleanup
            temp=wd/'cleanup'
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(cleanup.read_text())
            regenerated=list_cleanup.prepare(temp)
            need(regenerated==saved['sources'] and
                 saved['compiler']=='go version go1.26.12 linux/amd64','leaf retention')
            if (lab/'raw/controls/stages/builds.json').exists():
                previous=json.loads((lab/'raw/controls/stages/builds.json').read_text())
                if 'sources' in previous:previous=previous['sources']
                need(previous['safe8']['library']==regenerated['safe8']['library'],'review-first before cleanup')
            print('PASS independent cleanup on three stages incl reversal')
        itemcap=lab/'raw/controls/itemcap/builds.json'
        if itemcap.exists():
            import item_cap
            temp=wd/'itemcap'
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(itemcap.read_text())
            need(item_cap.prepare(temp)==saved['sources'] and
                 saved['compiler']=='go version go1.26.12 linux/amd64','bounded children')
            print('PASS bounded child traversal')
        linear=lab/'raw/controls/linear/builds.json'
        if linear.exists():
            import linear_items
            temp=wd/'linear'
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(linear.read_text())
            need(linear_items.prepare(temp)==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64','linear items')
            print('PASS regenerated unrolled lists')
        challenge=lab/'raw/controls/challenge/builds.json'
        if challenge.exists():
            import size_challenge
            temp=wd/'challenge'
            temp.mkdir()
            os.environ['D']=str(temp)
            tested=size_challenge.prepare(temp)
            saved=json.loads(challenge.read_text())
            need(tested==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64','equal sizes')
            for key in ('revised','scaledRows','countRows'):
                need(tested[key]['library']==proof[key]['library'],key)
            print('PASS matched 64 KiB frames and compact rows')
        for study in ('static','staticappend'):
            path=lab/'raw/controls'/study
            if not (path/'builds.json').exists():continue
            import static_write
            temp=wd/study
            temp.mkdir()
            os.environ['D']=str(temp)
            measured=static_write.prepare(temp,stored=path/'schema.json',append=study=='staticappend')
            saved=json.loads((path/'builds.json').read_text())
            need(measured==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64',study)
            print('PASS regenerated all derived schema loops',study)
        payload_path=lab/'raw/controls/payload/builds.json'
        if payload_path.exists():
            import row_payload
            temp=wd/'payload'
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(payload_path.read_text())
            need(row_payload.prepare(temp)==saved['sources'] and
                 saved['compiler']=='go version go1.26.12 linux/amd64','payload rows')
            print('PASS single list helper')
        flat_path=lab/'raw/controls/flat/builds.json'
        if flat_path.exists():
            import flat_write
            temp=wd/'flat'
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(flat_path.read_text())
            need(flat_write.prepare(temp)==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64','row writing')
            print('PASS lookup, sizing and bulk writer sources')
        peek_path=lab/'raw/controls/roothint/builds.json'
        if peek_path.exists():
            import root_hint
            temp=wd/'roothint'
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(peek_path.read_text())
            need(root_hint.prepare(temp)==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64','root hints')
            print('PASS bounded root inspection')
        schema_path=lab/'raw/controls/schema/builds.json'
        if schema_path.exists():
            import schema_effect
            temp=wd/'schema'
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(schema_path.read_text())
            need(schema_effect.prepare(temp)==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64','views')
            print('PASS schema differences on the same wire bytes')
        import capacity
        for mode in capacity.modes:
            study='capacity-'+mode
            path=lab/'raw/controls'/study/'builds.json'
            if not path.exists():continue
            temp=wd/study
            temp.mkdir()
            os.environ['D']=str(temp)
            tested=capacity.prepare(temp,mode)
            saved=json.loads(path.read_text())
            need(tested==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64',study)
            need(tested['sized8']['library']==spec['release8']['library'],'PR #8')
            print('PASS regenerated append capacity experiment',mode)
        import wrapper_width
        for mode in wrapper_width.modes:
            study='deep-'+mode
            path=lab/'raw/controls'/study/'builds.json'
            if not path.exists():continue
            temp=wd/study
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(path.read_text())
            need(wrapper_width.prepare(temp,mode)==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64',study)
            print('PASS regenerated prediction through singleton lists',mode)
        import cold_append
        for mode in cold_append.modes:
            study='cold-'+mode
            path=lab/'raw/controls'/study/'builds.json'
            if not path.exists() and not full:continue
            temp=wd/study
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(path.read_text())
            need(cold_append.prepare(temp,mode)==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64',study)
            print('PASS regenerated isolated append candidate',mode)
        import arrival
        path=lab/'raw/controls/arrival/builds.json'
        if full or path.exists():
            temp=wd/'arrival'
            temp.mkdir()
            os.environ['D']=str(temp)
            saved=json.loads(path.read_text())
            need(arrival.prepare(temp)==saved['sources'] and saved['compiler']=='go version go1.26.12 linux/amd64','arrival')
            print('PASS regenerated nested order and combined patch builds')
        slots=lab/'raw/controls/listbands'
        if full or (slots/'builds.json').exists():
            import listbands
            primary=wd/'lists'
            primary.mkdir()
            os.environ['D']=str(primary)
            evidence=listbands.prepare(primary)
            records=sorted(slots.glob('builds*.json'))
            need(records,'missing list target records')
            for f in records:
                spec2=json.loads(f.read_text())
                need(evidence['source']==spec2['source'] and evidence['library']==spec2['library'] and
                     set(spec2['binaries'])==set(listbands.aliases) and len(set(spec2['binaries'].values()))==1,f)
            print('PASS list target builds',len(records))
        for env,gov,kind in [('go126','go1.26.12','long'),('go127','go1.27.5','long'),('ordinary','go1.26.12','ordinary')]:
            out=lab/'raw/confirm'/env
            if not full and not (out/'gains.csv').is_file():continue
            saved=json.loads((out/'builds.json').read_text())
            need(saved['trees']==spec and saved['patch']==sha256(patch.read_bytes()).hexdigest(),env)
            need(saved['toolchain']['GOVERSION']==gov and saved['workload']==kind,env)
            holdout.verify_order(out)
            print('PASS verified compiler, patch, three source trees and matching inputs',env)

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('repo',type=Path)
    parser.add_argument('--pack',action='store_true',help='write the local branch bundle and patches before checking')
    parser.add_argument('--full',action='store_true',help='also require all confirmation runs')
    args=parser.parse_args()
    check(args.repo.resolve(),args.pack,args.full)
