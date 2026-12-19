"""Repeat the grouped-map comparison on a second compiler, with unused seeds."""
from create import *
import tempfile
from fold import view
if subprocess.check_output(['go','env','GOVERSION'],text=True).strip()!='go1.27.5':raise SystemExit('Go 1.27.5 required')
for name,source in (('pr6g127','pr6'),('baseg127','base'),('foldgog127','foldgo'),('foldprobeg127','foldprobe')):
    root=d/name
    if name!='baseg127':shutil.copytree(d/source,root)
    if name=='foldprobeg127':
        path=view(root,Path(tempfile.mkdtemp(dir=d))/'redirect')
        (d/(name+'-overlay-path')).write_text(str(path))
        os.environ['GOFLAGS']='-overlay='+str(path)
    try:build(name)
    finally:os.environ.pop('GOFLAGS',None)
    if name=='pr6g127':shutil.copyfile(d/'pr6g127-incompatible.log',e/'raw/pr6g127-incompatible.log')
