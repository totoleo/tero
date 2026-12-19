"""Evaluate retiring oversized byte slabs after small messages without delaying decoding."""
from create import *
import csv,tempfile,random
from statistics import median
from summary import need,write

modes={'arena64':64,'arena256':256,'arenaAdaptive':0}
def patch(root,delay):
    f=root/'internal/jit/codec/dec_reuse.go'
    src=f.read_text()
    guard=(e/'cases/arena_decay.go.txt').read_text()
    if delay:
        guard=guard.replace('MONITOR','').replace('LIMIT',str(delay)).replace('AFTER','')
        hot='len(d.slab.buf)>=8*defaultSlabSize'
    else:
        guard=guard.replace('peak int','peak int\n prior int',1)
        guard=guard.replace('MONITOR','''if a.watch!=0 {
            if n>a.prior{
                if a.shift<5{a.shift++}
                a.watch=0
            }else{
                a.watch--
                if a.watch==0 && a.shift>0{a.shift--}
            }
        }''').replace('LIMIT','(uint16(64)<<a.shift)').replace('AFTER','a.prior=size; a.watch=uint16(512)<<a.shift')
        hot='len(d.slab.buf)>=8*defaultSlabSize || d.age.watch!=0'
    src=src.replace('type ReusableDecoder struct {','type ReusableDecoder struct {\n age arenaAge',1)
    src=src.replace('func (d *ReusableDecoder) Reset() {','func (d *ReusableDecoder) Reset() {\n d.age=arenaAge{}',1)
    assert src.count('d.slab.pos = 0')==2
    i=src.index('d.slab.pos = 0',src.index('func (d *ReusableDecoder) DecodeObject('))
    src=src[:i]+'if '+hot+' {d.checkArena(len(buf))}\n'+src[i:]
    f.write_text(src+'\n'+guard)
    subprocess.run(['gofmt','-w',f],check=True)

from arena_summary import calculate

def probe(folder):
    folder.mkdir(exist_ok=False)
    versions=['accepted',*modes]
    with tempfile.TemporaryDirectory(dir=d) as tmp:
        env=dict(os.environ,GOMAXPROCS='1',GOGC='100')
        for v in versions:
            root=Path(tmp)/v
            shutil.copytree(d/v,root)
            shutil.copyfile(e/'extra/arena_test.go',root/'internal/jit/codec/arena_test.go')
            subprocess.run(['go','test','-mod=readonly','-c','-o',root/'test','./internal/jit/codec'],cwd=root,env=env,check=True)
        random.Random(7433).shuffle(versions)
        for i in range(8):
            order=versions if i<4 else list(reversed(versions))
            offset=i%4
            for v in order[offset:]+order[:offset]:
                root=Path(tmp)/v
                with (folder/(v+'-'+str(i)+'.log')).open('w') as f:
                    subprocess.run(['taskset','-c',os.getenv("CPU","2"),root/'test','-test.run','^TestArenaSpikes$','-test.v'],cwd=root,env=env,check=True,stdout=f,stderr=subprocess.STDOUT)
    write(folder/'summary.csv',calculate(folder))

if __name__=='__main__':
    if not (d/'bin/accepted.test').exists():build('accepted')
    for v,delay in modes.items():
        if not (d/v).exists():
            shutil.copytree(d/'accepted',d/v)
            patch(d/v,delay)
        build(v)
    probe(e/'raw/arena-spikes')
