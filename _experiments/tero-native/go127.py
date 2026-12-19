"""Use the same benchmark, names and generator to isolate Go release sensitivity."""
from create import *
import tempfile
sys.path.insert(0,str(e/'opt-in'))
from overlay import overlay
if subprocess.check_output(['go','env','GOVERSION'],text=True).strip()!='go1.27.5':
    raise SystemExit('Go 1.27.5 required')
for v,src in [('baseg127','base'),('nativeg127','native'),('probeg127','finalprobe')]:
    if (d/v).exists():raise ValueError(v)
    shutil.copytree(d/src,d/v)
    if src=='finalprobe':
        path=overlay(d/v,Path(tempfile.mkdtemp(dir=d))/'redirect')
        (d/(v+'-overlay-path')).write_text(str(path))
        os.environ['GOFLAGS']='-overlay='+str(path)
    build(v)
    os.environ.pop("GOFLAGS",None)

