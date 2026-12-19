"""Create a dependency-light subset containing two stock Go snapshots, an optional patch and the offline runner."""
from pathlib import Path
from hashlib import sha256
import argparse,gzip,io,json,tarfile,zipfile

base=Path(__file__).resolve().parent

def compact(destination,with_demo):
    paths=['recipe.html','check-recipe.js','simulate.py','field_noise.py','schema_views.py','list_series.py','cases/list_series_test.go.txt','row_permutation.py','cases/permutation_test.go.txt','list_targets.py','cases/list_target_test.go.txt','client_report.py','leverage.py','check_cli.py','summary.py','seed_rates.py','harness.py','run.py',
           'create.py','rebuild.py','policy.py','append_lab.py','buffers.py','extra/buffers_test.go','snapshot.py',
           'row-count.patch','count-head.json','count-proof.json',
           'row-guard.patch','guard-head.json','guard-proof.json','geometry.patch','bench/simlab_linux_test.go','bench/rpclab_linux_test.go',
           'bench/binding.json','sources/base.tar.gz']
    paths.extend(['patch_choices.py','encoder-patches.json','append-width.patch','append-wrappers.patch','list-payload.patch'])
    paths.extend(['review-ready.patch','performance-guarded.patch','performance-counted.patch',
                  'empty-append.patch','empty-head.json','review-builds.json','append-adaptive.patch','decay-head.json'])
    files={k:(base/k).read_bytes() for k in paths}
    files['README.md']=(base/'SIMULATOR.md').read_bytes()
    with tarfile.open(base/'sources/base.tar.gz') as src:files['LICENSE']=src.extractfile('LICENSE').read()
    for path,keys in [('heads.json',('PR8','perf/tero-eager-rows')),('sources/index.json',('release8','accepted'))]:
        info=json.loads((base/path).read_text())
        files[path]=(json.dumps({k:info[k] for k in keys},indent=2)+'\n').encode()
    buffer=io.BytesIO()
    with tarfile.open(base/'sources/diffs.tar.gz') as src,tarfile.open(mode='w',fileobj=buffer) as part:
        for alias in ('release8','accepted'):
            f=alias+'.patch'
            part.addfile(src.getmember(f),src.extractfile(f))
    files['sources/diffs.tar.gz']=gzip.compress(buffer.getvalue(),compresslevel=9,mtime=0)
    if with_demo:
        root=base/'example'
        for f in root.iterdir():
            if f.is_file() and f.suffix in ('.gz','.html','.csv','.json','.jsonl'):
                files['example/'+f.name]=f.read_bytes()
        if 'example/result.html' not in files:raise ValueError('Example missing')
        files['README.md']+=b'\n'+('## 随包示例\n\n打开 [example/result.html](example/result.html) 可查看上面 10% 额外嵌套的实测结果。用 '+chr(96)+'python3 -B check_cli.py example'+chr(96)+' 可离线从原始记录复核示例。\n').encode()
    files['SHA256SUMS']=''.join(f'{sha256(body).hexdigest()}  {k}\n' for k,body in sorted(files.items())).encode()
    with zipfile.ZipFile(destination,'x',compression=zipfile.ZIP_DEFLATED,compresslevel=9) as z:
        for name,body in sorted(files.items()):
            info=zipfile.ZipInfo('tero-simulator/'+name,date_time=(2026,12,18,0,0,0))
            info.external_attr=0o100644<<16
            z.writestr(info,body,compress_type=zipfile.ZIP_DEFLATED,compresslevel=9)
    with zipfile.ZipFile(destination) as z:
        if z.testzip() is not None or len(z.namelist())!=len(files):raise ValueError('archive integrity')
    print('Archive',destination,sha256(destination.read_bytes()).hexdigest(),destination.stat().st_size, 'bytes',len(files),'files')

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('output',type=Path)
    p.add_argument('--example',action='store_true')
    a=p.parse_args()
    compact(a.output,a.example)
