"""Quantify the two hot paths separately on top of the three fixes."""
from create import *
def splice(dst,src,left,right):
    i=dst.index(left)
    a=src.index(left)
    return dst[:i]+src[a:src.index(right,a)]+dst[dst.index(right,i):]
def ablate(v,skip):
    root=d/v
    if root.exists():raise ValueError('Use a new name')
    shutil.copytree(d/'native',root)
    p=root/'internal/jit/codec'
    f=p/'dec_runtime.go'
    s=f.read_text()
    ref=(d/'clean/internal/jit/codec/dec_runtime.go').read_text()
    (p/'short_strings_test.go').unlink()
    if skip=='tags':
        s=splice(s,ref,'// A miss leaves the cursor and dst untouched for dStr.', 'case sliceAllocBinary:')
        s=s[:s.index('// Finish a three-string list')]+s[s.index('// Check both entries before'):]
    elif skip=='map':
        s=splice(s,ref,'case vm.ExitDecodeMap:', 'case vm.ExitSkipField:')
        s=splice(s,ref,'func decodeMapList(', 'func decodeIntMaps[')
        s=s[:s.index('// Check both entries before')]+s[s.index('// Decode adjacent key/value strings'):]
    else:raise ValueError(skip)
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
    build(v)
if __name__=='__main__':
    for pair in sys.argv[1:]:ablate(*pair.split(':'))
