from create import *
from isolate import fix

def combo(name,decoder,encoder):
    p=load(name)
    for file in ('ir.go','emit_a64.go','emit_x64.go','dec_runtime.go','../vm/trampoline.go'):
        shutil.copyfile(d/decoder/'internal/jit/codec'/file,p/file)
    shutil.copyfile(d/encoder/'internal/jit/codec/enc_runtime.go',p/'enc_runtime.go')
    fix(p)
    return p
if __name__=='__main__':
    for arg in sys.argv[1:]:
        name,dec,enc=arg.split(':')
        combo(name,dec,enc)
        build(name)
