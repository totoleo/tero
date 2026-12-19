"""Go string loops in the slice-allocation handler. Measure VM dispatch and copy policies."""
from create import *
import json
SEQ="""
// Return the complete prefix. The JIT handles an exceptional next item
// at exactly the same source and destination offsets as its normal loop.
func fillStringPrefix(src []byte, dst []string, slab *noscanSlab) (int,int) {
    pos:=0
    for i:=range dst {
        if len(src)-pos<4 {return pos,i}
        n:=int(binary.BigEndian.Uint32(src[pos:]))
        if n>defaultSlabSize/2 || n>len(src)-pos-4 {return pos,i}
        pos+=4
        if n==0 {
            dst[i]=""
            continue
        }
        if n>len(slab.buf)-slab.pos {slab.ensure(n,1)}
        out:=slab.buf[slab.pos:slab.pos+n]
        copy(out,src[pos:pos+n])
        dst[i]=unsafe.String(unsafe.SliceData(out),n)
        pos+=n
        slab.pos+=n
    }
    return pos,len(dst)
}
"""
VIEW="""
// Bound any extra retention to one normal page. Include the length words
// in the owned copy to test how much small memmoves cost in this workload.
func fillStringPrefix(src []byte,dst []string,slab *noscanSlab)(int,int){
    var ends [128]uint16
    pos,done:=0,0
    for done<len(dst){
        count,consumed:=0,0
        for count<len(ends) && count<len(dst)-done {
            if len(src)-pos-consumed<4{break}
            n:=int(binary.BigEndian.Uint32(src[pos+consumed:]))
            if n>defaultSlabSize/2 || n>len(src)-pos-consumed-4{break}
            if consumed+4+n>len(slab.buf)-slab.pos{break}
            consumed+=n+4
            ends[count]=uint16(consumed)
            count++
        }
        if count==0{
            if len(src)-pos<4{return pos,done}
            n:=int(binary.BigEndian.Uint32(src[pos:]))
            if n>defaultSlabSize/2 || n>len(src)-pos-4{return pos,done}
            dst[done]=slab.allocString(src[pos+4:pos+4+n])
            pos+=4+n
            done++
            continue
        }
        target:=slab.buf[slab.pos:slab.pos+consumed]
        copy(target,src[pos:pos+consumed])
        data:=unsafe.String(unsafe.SliceData(target),consumed)
        start:=0
        for j:=0;j<count;j++ {
            end:=int(ends[j])
            if end==start+4 {dst[done+j]=""} else {dst[done+j]=data[start+4:end]}
            start=end
        }
        done+=count
        pos+=consumed
        slab.pos+=consumed
    }
    return pos,done
}
"""
def prepare(v,mode):
    if (d/v).exists():raise ValueError(v)
    shutil.copytree(d/'native',d/v)
    f=d/v/'internal/jit/codec/dec_runtime.go'
    s=f.read_text()
    key='// A miss leaves the cursor and dst untouched for dStr.'
    start=s.index(key)
    stop=s.index('case sliceAllocBinary:',start)
    head=s[start:stop]
    if mode=='all':
        head=head[:head.index('if cnt == 3')]+'if '+head[head.index('slab.reusable && cnt >= 16'):]
    cond={'all':'','long':' if cnt>=8 && !slab.reusable ','span':' if cnt>=16 && !slab.reusable ','tiny':' if cnt<=8 '}[mode]
    s=s[:start]+head.rstrip()+""" else """+cond+"""{
        advanced,done:=fillStringPrefix(buf[ctx.IC:],unsafe.Slice((*string)(elemBase),cnt),slab)
        ctx.IC+=int64(advanced)
        slabBase=unsafe.Pointer(unsafe.SliceData(slab.buf))
        ctx.SlabPtr=uintptr(slabBase)
        ctx.SlabPos=int64(slab.pos)
        ctx.SlabCap=int64(len(slab.buf))
        if done==cnt {
            top.Counter=0
            decodedInGo=true
        } else {
            elemBase=unsafe.Add(elemBase,uintptr(done)*unsafe.Sizeof(""))
            cnt-=done
        }
    }
    """+s[stop:]+(VIEW if mode=='span' else SEQ)
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
    build(v)
if __name__=='__main__':
    for pair in sys.argv[1:]:
        prepare(*pair.split(':'))
