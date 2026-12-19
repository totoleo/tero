from pathlib import Path
import os, shutil, sys, subprocess

d=Path(os.environ['D']).resolve()
e=Path(__file__).resolve().parent

def load(v):
    if not v.isidentifier() or v in ("base","dev"): raise ValueError(v)
    root=d/v
    if not root.exists():shutil.copytree(d/"base",root)
    return root/"internal/jit/codec"

def hotdecode(s,mode):
    marker='raw, newIC, err := decodeMap(md, buf, int(ctx.IC), slab, cur, depth, stash)'
    fast="""if md.fast==mapFastStrStr {
            if m,n:=tryTwoStrings(buf[ctx.IC:],slab,stash,md.rtKey); n!=0 {
                *(*map[string]string)(dst)=m
                ctx.IC+=int64(n)
                ctx.SlabPos=int64(slab.pos)
                pc=prog.entryPC+uintptr(ctx.ResumeOff)
                continue
            }
        }
        """
    assert s.count(marker)==1
    s=s.replace(marker,fast+marker,1)
    key='raw, end, err := decodeMap(md, buf, pos, slab, cur, depth, stash)'
    assert s.count(key)>=1
    s=s.replace(key,"""if md.fast==mapFastStrStr {
        if m,n:=tryTwoStrings(buf[pos:],slab,stash,md.rtKey); n!=0{
             items[i]=*(*unsafe.Pointer)(unsafe.Pointer(&m))
             pos+=n
             continue
        }
    }
    """+key,1)
    body="""
// Only consume on a full hit. All malformed, truncated or oversized
// entries retry through the generic decoder for its exact error offset.
func tryTwoStrings(b []byte, s *noscanSlab, stash *reuseStash, key uintptr) (map[string]string,int) {
    if len(b)<22 || binary.BigEndian.Uint16(b)!=0x0b0b || binary.BigEndian.Uint32(b[2:])!=2 {return nil,0}
    limit:=len(b)-22
    a:=int(binary.BigEndian.Uint32(b[6:]))
    if a>limit{return nil,0}
    x:=int(binary.BigEndian.Uint32(b[10+a:]))
    ax:=a+x
    if ax>limit{return nil,0}
    c:=int(binary.BigEndian.Uint32(b[14+ax:]))
    axc:=ax+c
    if axc>limit{return nil,0}
    y:=int(binary.BigEndian.Uint32(b[18+axc:]))
    n:=axc+y
    if n>limit || n>defaultSlabSize/2 || n+PAD>len(s.buf)-s.pos {return nil,0}
    out:=s.buf[s.pos:s.pos+n+PAD]
    s.pos+=n+PAD
    FILL
    m:=reuseOrMakeMap[string,string](stash,key,2)
    m[k1]=v1
    m[k2]=v2
    return m,22+n
}
"""
    if mode=='one':
        body=body.replace('PAD','12').replace('FILL','''copy(out,b[10:22+n])
        raw:=unsafe.String(unsafe.SliceData(out),len(out))
        k1,v1,k2,v2:=raw[:a],raw[4+a:4+ax],raw[8+ax:8+axc],raw[12+axc:]''')
    elif mode=='tight':
        body=body.replace('PAD','0').replace('FILL','''copy(out[:a],b[10:10+a])
        copy(out[a:ax],b[14+a:14+ax])
        copy(out[ax:axc],b[18+ax:18+axc])
        copy(out[axc:n],b[22+axc:22+n])
        raw:=unsafe.String(unsafe.SliceData(out),n)
        k1,v1,k2,v2:=raw[:a],raw[a:ax],raw[ax:axc],raw[axc:]''')
    elif mode=='short':
        body=body[:body.index('    limit:=')]+'''orig:=s.pos
        k1,v1,f:=tryStringEntry(b[6:],s)
        if f==0 {return nil,0}
        k2,v2,t:=tryStringEntry(b[6+f:],s)
        if t==0 {s.pos=orig;return nil,0}
        n:=f+t-16
        '''+body[body.index('m:=reuseOrMakeMap'):]
    else: raise ValueError(mode)
    body=body.replace('s.pos+n+0','s.pos+n').replace('n+0','n')
    return s+body

def build(v):
    root=d/v
    env=dict(os.environ,FRUGAL_NO_JIT='0',FRUGAL_CONTRACT_BACKEND='jit')
    files=['archetypes_test.go','api_contract_test.go']+[f.name for f in sorted((root/'tests').glob('synthetic_*test.go'))]+['simlab_linux_test.go','rpclab_linux_test.go']
    cmd=['go','test','-mod=readonly','-c','-o',d/'bin'/(v+'.test')]+files
    subprocess.run(cmd,env=env,cwd=root/'tests',check=True)
    link=d/'bin'/(v+'.rpc.test')
    if not link.exists():link.symlink_to(v+'.test')
    with (d/(v+'-check.log')).open('w') as f:
        checks=[d/'bin'/(v+'.test'),'-test.run','^Test(APIContract.*|Synthetic.*)$','-test.v']
        if v in ('pr6','pr6g127','legacy6'):
            # PR #6 cannot decode the i32-keyed short struct list fixture.
            # Preserve the failure as evidence, and omit all profiles using it.
            with (d/(v+'-incompatible.log')).open('w') as before:
                bad=subprocess.run([checks[0],'-test.v','-test.run','^TestSyntheticCompatibility$/^Nested$'],env=env,cwd=root/'tests',stdout=before,stderr=subprocess.STDOUT)
            msg=(d/(v+'-incompatible.log')).read_text()
            if bad.returncode!=1 or 'FAIL: TestSyntheticCompatibility/Nested' not in msg or 'ShortI32' not in msg:
                raise ValueError('Check PR #6 compatibility before using it as a baseline. '+msg[-500:])
            checks+=['-test.skip','^TestSyntheticCompatibility$/^Nested$']
        subprocess.run(checks,env=env,cwd=root/'tests',stdout=f,stderr=subprocess.STDOUT,check=True)
    print('built',v,flush=True)

def variant(v,mode):
    repo=load(v)
    dec=repo/'dec_runtime.go'
    enc=repo/'enc_runtime.go'
    code=(d/'base/internal/jit/codec/dec_runtime.go').read_text()
    if mode in ('one','tight','short'): code=hotdecode(code,mode)
    dec.write_text(code)
    subprocess.run(['gofmt','-w',dec],check=True)
    build(v)

if __name__=='__main__':
    for name in sys.argv[1:]:variant(name,name)

