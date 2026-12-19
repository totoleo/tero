from create import *
import tempfile
def run(v):
    dest=e/'raw/resident'
    dest.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=d) as td:
        src=Path(td)/v
        shutil.copytree(d/v,src)
        shutil.copyfile(e/'extra/size_test.go',src/'internal/jit/codec/decoder_resident_test.go')
        env=dict(os.environ,GOMAXPROCS="1")
        log=dest/(v+'.log')
        with log.open("w") as out:
            subprocess.run(['go','test','-mod=readonly','-v','-count=2','-run','^TestDecoderResidentSize$','./internal/jit/codec'],env=env,cwd=src,check=True,stdout=out,stderr=subprocess.STDOUT)
        print(v,[s for s in log.read_text().splitlines() if s.startswith('SIZE ')],flush=True)
if __name__=='__main__':
    for v in sys.argv[1:]:run(v)
