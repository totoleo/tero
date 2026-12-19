"""Isolate prediction of append capacity and a preflight for likely overflow."""
import buffers
from create import *

def amend(root,split=False,check=False,probe=False):
    f=root/'internal/jit/codec/enc_runtime.go'
    s=f.read_text()
    if split:
        s=s.replace('"math"','"math"\n"math/bits"',1)
        s=s.replace('encSizeHint atomic.Uint32','encSizeHint atomic.Uint32\n advice *sizeAdvice',1)
        s=s.replace('return &encProg{\n\t\tentryPC:', 'return &encProg{\n advice:newSizeAdvice(vt),\n entryPC:',1)
        assert 'advice:newSizeAdvice(vt)' in s
        s=s.replace('hint := int(prog.encSizeHint.Load())','''sizeHint:=&prog.encSizeHint
        if prog.advice!=nil { sizeHint=prog.advice.slot(dataPtr) }
        hint:=int(sizeHint.Load())''')
        assert s.count('prog.encSizeHint.Store')==3
        s=s.replace('prog.encSizeHint.Store','sizeHint.Store')
        s+='\n'+(e/'cases/size_advice.go.txt').read_text()
    if check:
        # If a message will fit, preserve its current buffer. Errors and
        # unknown lengths take the original path.
        marker='if avail == 0 || (base > 0 && hint > 0 && avail < hint) {'
        assert marker in s
        s=s.replace(marker,'''if base==0 && avail>0 && avail<hint/2 {
            if exact,e:=runEncode(prog,nil,nil,wp);e==nil && exact>avail{
                dst=make([]byte,0,exact)
            }
        }
        '''+marker,1)
    if probe:
        s+='\nvar SizingTrace struct { Attempts, Retry, Requested, Preflight, Total int64 }\n'
        s=s.replace('out := dst[base:cap(dst)]','''SizingTrace.Attempts++
            SizingTrace.Requested+=int64(cap(dst)-base)
            out := dst[base:cap(dst)]''',1)
        s=s.replace('if errors.Is(err, errNoMem) {','if errors.Is(err, errNoMem) { \n SizingTrace.Retry++',1)
        s=s.replace('if base==0 && avail>0 && avail<hint/2 {','if base==0 && avail>0 && avail<hint/2 { SizingTrace.Preflight++',1)
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)

def variants():
    for name,space,split,check in [
        ('splitNil',0,True,False),('split1K',1024,True,False),
        ('check1K',1024,False,True),('both1K',1024,True,True)]:
        target=d/name
        if not target.exists():
            shutil.copytree(d/'accepted',target)
            amend(target,split,check)
            buffers.patch(target,space,True)
        buffers.variant(name,space,True)

if __name__=='__main__':variants()
