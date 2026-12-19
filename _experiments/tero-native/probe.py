from candidates import *
sys.path.insert(0,str(e/'opt-in'))
from overlay import overlay
import tempfile
def prepare(v,decoder='vanilla'):
    p=candidate(v,decoder)
    src=d/v
    shutil.copyfile(e/'opt-in/read_test.go.txt',p/'group_probe_test.go')
    dest=Path(tempfile.mkdtemp(dir=d))/'map-build'
    path=overlay(src,dest)
    (d/(v+'-overlay-path')).write_text(str(path))
    os.environ['GOFLAGS']='-overlay='+str(path)
    log=e/'raw/optional'
    log.mkdir(exist_ok=True)
    with (log/(v+'-check.log')).open('w') as w:
        subprocess.run(['go','test','-mod=readonly','-count=1','-run','^(TestTero|TestReus|TestLargeStringSlotOwnership|TestShortStrings)','-v','./internal/jit/codec'],cwd=src,stdout=w,stderr=subprocess.STDOUT,check=True)
    build(v)
if __name__=='__main__':
    for config in sys.argv[1:]:
        os.environ.pop("GOFLAGS",None)
        prepare(*config.split(':'))
