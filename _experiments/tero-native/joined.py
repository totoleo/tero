"""Two-factor experiment on the final candidate. Read-only Go overlay × public write entry point."""
from create import *
from fold import view
import tempfile
if __name__=="__main__":
    if os.getenv('GOFLAGS'):raise SystemExit('Start with an unmodified build environment')
    for name,origin in [('joinedRead','accepted'),('joinedAppend','appendAccepted')]:
        root=d/name
        shutil.copytree(d/origin,root)
        redirect=view(root,Path(tempfile.mkdtemp(dir=d))/'view')
        (d/(name+'-overlay-path')).write_text(str(redirect))
        os.environ['GOFLAGS']='-overlay='+str(redirect)
        try:
            build(name)
        finally:
            os.environ.pop('GOFLAGS',None)
