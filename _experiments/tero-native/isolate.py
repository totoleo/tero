from create import *
def fix(p):
    f=p/'dec_runtime.go'
    s=f.read_text()
    marker='slot := (*string)(slab.allocStrSlot())\n\t\t\t\t\t*slot = unsafe.String(unsafe.SliceData(cp), n)'
    assert s.count(marker)==1
    s=s.replace(marker, """// A pointer into strBuf keeps every slot alive, including
                    // slots filled by later decodes. Keep large payloads out
                    // of that shared array in the owning decoder.
                    slot := new(string)
                    *slot = unsafe.String(unsafe.SliceData(cp), n)""")
    a=s.index('slot := new(string)',s.index('case vm.ExitAllocLargeStr:'))
    b=s.index('syncStrSlabCtx(ctx, slab)',a)
    f.write_text(s[:b].rstrip()+s[b+len('syncStrSlabCtx(ctx, slab)'):])
    subprocess.run(['gofmt','-w',f],check=True)
if __name__=='__main__':
    for v in sys.argv[1:]:
        p=load(v)
        (p/'dec_runtime.go').write_text((d/'base/internal/jit/codec/dec_runtime.go').read_text())
        fix(p)
        build(v)
