"""Keep simulator patch sets in sync with the libraries in the unmodified archetype benchmark."""
import argparse,json,os,tempfile
from pathlib import Path
from hashlib import sha256
from encoder_review import checkout,apply
from empty_review import base,lab,need,ref
import patch_choices,archetypes

def check(repo,pack=False):
    names=dict(ready='safeClean',guarded='guardClean',counted='countClean',empty='emptyOnly',combined='both')
    with tempfile.TemporaryDirectory() as tmp:
        root=Path(tmp)
        os.environ['D']=tmp
        from snapshot import digest
        p=root/'git'
        checkout(p,repo)
        libraries=archetypes.sources(root,repo)
        initial=ref(p,'write-tree')
        diffs={}
        sources={}
        for key,option in names.items():
            patches=patch_choices.patches[key]
            need(patches==archetypes.variants[option],key)
            for patch in patches:
                tree=apply(p,patch)
                diffs[patch]=sha256((lab/(patch+'.patch')).read_bytes()).hexdigest()
            code={k:(p/k).read_bytes() for k in ref(p,'ls-files').splitlines() if not k.startswith(('docs/','tests/'))}
            need(digest(code)==libraries[option]['library'],key)
            if key=='empty':need(patch_choices.ids(key)[1]==dict(library=digest(code),tree=tree),key)
            else:sources[key]=dict(library=digest(code),tree=tree)
            for patch in patches[::-1]:apply(p,patch,True)
            need(ref(p,'write-tree')==initial,key)
            print('PASS',key,tree,digest(code))
        data=dict(base=base,diffs=diffs,sources=sources)
        out=lab/'review-builds.json'
        if pack:out.write_text(json.dumps(data,indent=2)+'\n')
        need(data==json.loads(out.read_text()),out)
        for k in sources:need(patch_choices.ids(k)[1]==sources[k],k)
    print('PASS patches, review trees and unmodified BenchmarkArchetypes inputs')

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('repo',type=Path)
    p.add_argument('--pack',action='store_true')
    a=p.parse_args()
    check(a.repo.resolve(),a.pack)
