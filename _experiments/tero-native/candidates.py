from create import *

def candidate(v,decoder):
    p=load(v)
    for src in ('dec_reuse.go','reuse_overlap_test.go','string_slot_test.go','short_strings_test.go','dec_runtime.go'):
        shutil.copyfile(d/'dev/internal/jit/codec'/src,p/src)
    if decoder!='clean':
        for src in ('ir.go','dec_runtime.go','eager_rows.go'):
            path=d/decoder/'internal/jit/codec'/src
            if path.exists():shutil.copyfile(path,p/src)
    return p
if __name__=='__main__':
    for argv in sys.argv[1:]:
        name,decoder=argv.split(':')
        candidate(name,decoder)
        build(name)
