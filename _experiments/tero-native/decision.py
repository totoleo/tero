"""Control for two alternatives to a row-count cut-off using independent inputs."""
import os,json,shutil,subprocess,sys
from pathlib import Path
from summary import need
from rightsize import sub

lab=Path(__file__).resolve().parent
versions=['geometry8','admit','ratio','fit']
profiles='GroupsWide,TenWide,GroupsVaried,TenVaried,OneI32Varied,OneI32Wide,OneI32Even,OneI32,Plus20Varied,Plus20Wide,Plus20'
def patch(root,mode):
    folder=root/'internal/jit/codec'
    files=[folder/n for n in ['dec_reuse.go','dec_reuse_rows.go','dec_reuse_leaf_rows.go','dec_runtime.go']]
    r,m,f,g=[p.read_text() for p in files]
    r=sub(r,'type reuseStash struct {','type reuseStash struct {\n wireSize uint16')
    r=sub(r,'rowPhase uint8 // 1..64','wireSize uint16\n rowPhase uint8 // 1..64')
    r=sub(r,'''stash = &d.stash
		harvestAndZeroRoot''','''stash = &d.stash
        stash.wireSize=uint16(len(buf))
        if len(buf)>65535{stash.wireSize=65535}
        harvestAndZeroRoot''')
    r=sub(r,'s.renewGroup = phase / rowMapRenewalStep\n\t\t}', '''s.renewGroup = phase / rowMapRenewalStep
        }
        if int(e.wireSize)>2*int(s.wireSize) {
            s.renewGroup=renewEveryGroup
        }''')
    r=sub(r,'gen: s.gen, rowPhase: phase}', 'gen: s.gen, rowPhase: phase,wireSize:s.wireSize}')
    r=sub(r,'if !stash.skipRows && depth+1 < maxHarvestDepth {','if !stash.skipRows && stash.renewGroup!=renewEveryGroup && depth+1 < maxHarvestDepth {')
    m=sub(m,'if depth >= maxHarvestDepth || data == nil','if s.renewGroup==renewEveryGroup || depth >= maxHarvestDepth || data == nil')
    f=sub(f,'if len(m) <= maxStashSlices {','if len(m) <= maxStashSlices && s.renewGroup!=renewEveryGroup {')
    g=sub(g,'''if ptrs == nil {
		ptrs = make([]unsafe.Pointer, cnt)''','''if ptrs == nil {
        if stash!=nil && stash.leafRows {
            return readFreshRow(md.vBacking,vProg,cnt,buf,pos,slab,child,depth,md.v.V.V.S.Size())
        }
		ptrs = make([]unsafe.Pointer, cnt)''')
    if mode=='fit':
        # Only leaf-only map destinations access this pool. Prefer exact lengths
        # and bound all lookups, including unsuccessful searches, to eight rows.
        r=sub(r,'''items := s.slices[i].items
			for j := len(items) - 1; j >= 0; j-- {''','''items := s.slices[i].items
            if s.leafRows {
                best:=-1
                for j:=len(items)-1;j>=0 && j>=len(items)-8;j--{
                    if items[j].cap<minCap {continue}
                    if best<0||items[j].cap<items[best].cap { best=j }
                    if items[j].cap==minCap{break}
                }
                if best<0{return nil,0}
                it:=items[best]
                last:=len(items)-1
                items[best]=items[last]
                items[last]=sliceItem{}
                s.slices[i].items=items[:last]
                s.totalSlices--
                return it.data,it.cap
            }
            for j := len(items) - 1; j >= 0; j-- {''')
    else:
        need(mode=='ratio',mode)
    for p,body in zip(files,[r,m,f,g]):p.write_text(body)
    subprocess.run(['gofmt','-w',*files],check=True)

def execute(out,core='2'):
    from create import d,build
    from snapshot import files,digest
    from harness import equal
    from compress_records import compress
    sources={}
    for v in versions[2:]:
        target=d/v
        shutil.copytree(d/'geometryAccepted',target)
        patch(target,v)
        with (d/(v+'-unit.log')).open('w') as f:
            subprocess.run(['go','test','-mod=readonly','-count=2','-v','-run','^Test(Reus|MapList)','./internal/jit/codec'],
                           cwd=target,stdout=f,stderr=subprocess.STDOUT,check=True)
        build(v)
    for name in versions:
        content=files(d/name)
        bench,_=equal(content,files(d/'geometryAccepted'))
        sources[name]=dict(tree=digest(content),aligned=digest(bench),library=digest({k:v for k,v in content.items() if not k.startswith(('tests/','docs/'))}))
    cfg=json.loads((lab/'bench/geometry.json').read_text())
    extra=json.loads((lab/'bench/binding.json').read_text())['profiles']
    for name in ('OneI32','Plus20'):cfg['profiles'][name]=extra[name]
    (d/'decision.json').write_text(json.dumps(cfg,indent=2)+'\n')
    env=dict(os.environ,TERO_MIX_CONFIG=str(d/'decision.json'))
    subprocess.run([sys.executable,'-B',lab/'run.py','--cpu',core,'--versions',','.join(versions),'--out',out,
                  '--profiles',profiles,'--seeds','1667,3701,6827,9157','--rounds','6','--scale','3.5','--tail','0','--ops','Reuse,ReuseEdit'],env=env,check=True)
    for v in versions[2:]:
        shutil.copyfile(d/(v+'-unit.log'),out/(v+'-unit.log'))
    (out/'builds.json').write_text(json.dumps(sources,indent=2)+'\n')
    subprocess.run([sys.executable,'-B',lab/'summary.py',out],check=True)
    compress(out)
if __name__=='__main__':execute(Path(sys.argv[1]))
