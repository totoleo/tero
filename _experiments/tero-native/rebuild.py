"""Rebuild a named benchmark without modifying Tero, GOROOT or installed packages."""
import tarfile
import argparse, json, os, shutil, subprocess, sys, tempfile
from pathlib import Path
from create import build, d, e
from snapshot import digest,files

def rebuild(v,source_only,allow_probe):
    src=e/'sources'
    info=json.loads((src/'index.json').read_text())
    if v not in info or not v.isidentifier():raise ValueError('Unknown build '+v)
    mode=info[v]['overlay']
    if mode!='std' and not (allow_probe or source_only):
        raise ValueError('Use --allow-probe for isolated experimental toolchains')
    root=d/v
    root.mkdir(parents=True,exist_ok=False)
    subprocess.run(['tar','-xf',src/'base.tar.gz','-C',root],check=True)
    for f in ['simlab_linux_test.go','rpclab_linux_test.go']:
        shutil.copyfile(e/'bench'/f,root/'tests'/f)
    if (src/'diffs.tar.gz').exists():
        with tarfile.open(src/'diffs.tar.gz','r:gz') as archive:
            patch=archive.extractfile(v+'.patch').read()
    else:
        patch=(src/(v+'.patch')).read_bytes()
    if patch:
        subprocess.run(['git','apply','--whitespace=nowarn','-'],input=patch,cwd=root,check=True)
    actual=digest(files(root))
    if actual!=info[v]['sha256']:raise ValueError('Unexpected source tree '+v+' '+actual)
    print('verified',v,actual,flush=True)
    if source_only:return
    if v.endswith('g127') and subprocess.check_output(['go','env','GOVERSION'],text=True).strip()!='go1.27.5':
        raise ValueError('Use Go 1.27.5 for the release study')
    (d/'bin').mkdir(exist_ok=True)
    if os.environ.get('GOFLAGS'):raise ValueError('Start with GOFLAGS unset')
    try:
        if mode in ('probe','fold'):
            sys.path.insert(0,str(e/'opt-in'))
            if mode=='fold':from fold import view as overlay
            else:from overlay import overlay
            path=overlay(root,Path(tempfile.mkdtemp(dir=d))/'redirect')
            (d/(v+'-overlay-path')).write_text(str(path))
            os.environ['GOFLAGS']='-overlay='+str(path)
        elif mode in ('pair','group'):
            import groups,runtime
            if subprocess.check_output(['go','version'],text=True).strip()!='go version go1.26.12 linux/amd64':
                raise ValueError('Archived exploratory experiment requires Go 1.26.12 linux/amd64')
            path=groups.groupOverlay() if mode=='group' else runtime.overlay()
            (d/(v+'-overlay-path')).write_text(str(path))
        build(v)
    finally:
        os.environ.pop('GOFLAGS',None)
if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--sources',action='store_true',help='verify source trees without building')
    p.add_argument('--allow-probe',action='store_true',help='opt in to isolated Go overlays')
    p.add_argument('versions',nargs='+')
    args=p.parse_args()
    for name in args.versions:rebuild(name,args.sources,args.allow_probe)

