"""Bound harvesting work when successive nested payloads have different sizes."""
import argparse, json, os, shutil, subprocess, sys, tempfile
from pathlib import Path
from summary import need

lab=Path(__file__).resolve().parent
def sub(s,a,b):
    need(s.count(a)==1,(a,s.count(a)))
    return s.replace(a,b)
def patch(folder,mode):
    codec=folder/'internal/jit/codec'
    reuse=codec/'dec_reuse.go'
    rows=codec/'dec_reuse_rows.go'
    leaves=codec/'dec_reuse_leaf_rows.go'
    runtime=codec/'dec_runtime.go'
    r=reuse.read_text()
    m=rows.read_text()
    f=leaves.read_text()
    g=runtime.read_text()
    r=sub(r,'type reuseStash struct {','type reuseStash struct {\n rowLimit int')
    r=sub(r,'stash = &d.stash\n\t\tharvestAndZeroRoot','stash = &d.stash\n stash.rowLimit=8+len(buf)/32\n harvestAndZeroRoot')
    if mode=='admit':
        r=sub(r,'if !stash.skipRows && depth+1 < maxHarvestDepth {','if !stash.skipRows && depth+1 < maxHarvestDepth && (stash.rowLimit==0 || len(m)<=stash.rowLimit) {')
        m=sub(m,'if depth >= maxHarvestDepth || data == nil','if (s.rowLimit!=0 && n>s.rowLimit) || depth >= maxHarvestDepth || data == nil')
        f=sub(f,'if len(m) <= maxStashSlices {','if len(m) <= maxStashSlices && (s.rowLimit==0 || len(m)<=s.rowLimit) {')
    elif mode=='proportional':
        r=sub(r,'if visits >= maxStashSlices ||','if (stash.rowLimit!=0 && visits>=stash.rowLimit) || visits >= maxStashSlices ||')
        m=sub(m,'if depth >= maxHarvestDepth || data == nil','if (s.rowLimit!=0 && len(s.ranges)>=s.rowLimit) || depth >= maxHarvestDepth || data == nil')
        m=sub(m,'if s.totalMaps >= maxStashMaps {','if s.totalMaps >= maxStashMaps || (s.rowLimit!=0 && s.totalMaps>=s.rowLimit) {')
        f=sub(f,'budget := maxStashStructs','budget := maxStashStructs\n if s.rowLimit>0 && s.rowLimit<budget {budget=s.rowLimit}')
        f=sub(f,'for _, row := range m {','for _, row := range m {\n if budget<=0 {break}')
    else:
        raise ValueError(mode)
    # A leaf-only root has no eligible ordinary struct bucket. When a new
    # row is necessary, the already checked count can go to the fresh loop.
    g=sub(g,'''if ptrs == nil {
		ptrs = make([]unsafe.Pointer, cnt)''','''if ptrs == nil {
        if stash!=nil && stash.leafRows {
            return readFreshRow(md.vBacking,vProg,cnt,buf,pos,slab,child,depth,md.v.V.V.S.Size())
        }
		ptrs = make([]unsafe.Pointer, cnt)''')
    for p,body in ((reuse,r),(rows,m),(leaves,f),(runtime,g)):
        p.write_text(body)
    subprocess.run(['gofmt','-w',reuse,rows,leaves,runtime],check=True)

def screen(out):
    from create import build,d
    from snapshot import files,digest
    from harness import equal
    from compress_records import compress
    sources={}
    versions=['geometry8','geometryAccepted','admit','proportional']
    for name in versions[2:]:
        dest=d/name
        shutil.copytree(d/'geometryAccepted',dest)
        patch(dest,name)
        with (d/(name+'-unit.log')).open('w') as f:
            subprocess.run(['go','test','-v','-mod=readonly','-count=1','-run','^Test(Reus|MapList)','./internal/jit/codec'],
                           cwd=dest,stdout=f,stderr=subprocess.STDOUT,check=True)
        build(name)
    for name in versions:
        content=files(d/name)
        bench,_=equal(content,files(d/'geometryAccepted'))
        sources[name]=dict(tree=digest(content),aligned=digest(bench),library=digest({k:v for k,v in content.items() if not k.startswith(('tests/','docs/'))}))
    names='GroupsWide,TenWide,OneI32Varied,GroupsEven,TenEven,OneI32Even,Plus20Wide,Plus20Varied,Plus20Skew,OneI32Wide,GroupsSkew,TenSkew'
    env=dict(os.environ,TERO_MIX_CONFIG=str(lab/'bench/geometry.json'))
    subprocess.run([sys.executable,'-B',lab/'run.py','--cpu','2','--versions',','.join(versions),'--out',out,
                  '--profiles',names,'--seeds','2089,3769,6151,8779','--rounds','6','--scale','2.5','--tail','0','--ops','Reuse,ReuseEdit'],env=env,check=True)
    for name in versions[2:]:
        shutil.copyfile(d/(name+'-unit.log'),out/(name+'-unit.log'))
    (out/'builds.json').write_text(json.dumps(sources,indent=2)+'\n')
    subprocess.run([sys.executable,'-B',lab/'summary.py',out],check=True)
    compress(out)

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('out',type=Path)
    opt=parser.parse_args()
    screen(opt.out)
    from account import measure
    measure(opt.out.parent/'account')
