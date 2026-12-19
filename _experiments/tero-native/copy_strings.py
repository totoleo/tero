"""Bounded copies for short elements of long string lists."""
import stream,sys
from create import *
KERNEL="""
func fillStringPrefix(src []byte,dst []string,slab *noscanSlab)(int,int){
    used:=0
    rest:=slab.buf[slab.pos:]
    for i:=range dst {
        in:=src[used:]
        if len(in)<4 {
            slab.pos=len(slab.buf)-len(rest)
            return used,i
        }
        width:=int(binary.BigEndian.Uint32(in))
        in=in[4:]
        if width==0 {
            dst[i]=""
            used+=4
            continue
        }
        if FAST {
            FILL
        } else {
            if width>defaultSlabSize/2 || width>len(in) {
                slab.pos=len(slab.buf)-len(rest)
                return used,i
            }
            if width>len(rest) {
                slab.pos=len(slab.buf)-len(rest)
                slab.ensure(width,1)
                rest=slab.buf[slab.pos:]
            }
            copy(rest[:width],in[:width])
        }
        dst[i]=unsafe.String(unsafe.SliceData(rest),width)
        rest=rest[width:]
        used+=4+width
    }
    slab.pos=len(slab.buf)-len(rest)
    return used,len(dst)
}
"""
def kernel(mode):
    if mode=='bounded':
        guard='width<=64 && width<=len(in) && width<=len(rest)'
        copy="""
        switch {
        case width>=32:
            copy(rest[:32],in[:32])
            copy(rest[width-32:width],in[width-32:width])
        case width>=16:
            copy(rest[:16],in[:16])
            copy(rest[width-16:width],in[width-16:width])
        case width>=8:
            copy(rest[:8],in[:8])
            copy(rest[width-8:width],in[width-8:width])
        default:copy(rest[:width],in[:width])
        }
        """
    elif mode=='exact':
        guard='width<=defaultSlabSize/2 && width<=len(in) && width<=len(rest)'
        copy='copy(rest[:width],in[:width])'
    else:
        w=int(mode)
        guard=f'len(in)>={w} && len(rest)>={w} && width<={w} && len(dst)-i>{w//4}'
        copy=f'copy(rest[:{w}],in[:{w}])'
    return KERNEL.replace('FAST',guard).replace('FILL',copy)
if __name__=='__main__':
    for pair in sys.argv[1:]:
        v,mode=pair.split(':')
        stream.SEQ=kernel(mode)
        stream.prepare(v,'long')
