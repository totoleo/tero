"""Compare exact PR #6 production sources with PR #8 on the supported workload subset."""
from create import *
from snapshot import files,digest
import io,tarfile

def main():
    commit='22a872fa53672cd4831e00d3337a4e08354fc36c'
    target=d/'legacy6'
    if not target.exists():shutil.copytree(d/'release8',target)
    def library(path):
        return not path.startswith(('tests/','docs/','.github/')) and not path.endswith('_test.go')
    with tarfile.open(fileobj=io.BytesIO(subprocess.check_output(['git','archive',commit],cwd=os.environ['R']))) as arch:
        original={f.name:arch.extractfile(f).read() for f in arch if f.isfile() and library(f.name)}
    for path,blob in original.items():
        if (target/path).read_bytes()!=blob:(target/path).write_bytes(blob)
    checked={k:b for k,b in files(target).items() if library(k)}
    if checked!=original:raise SystemExit("PR #6 files differ")
    (e/'raw/legacy6-source.txt').write_text(commit+' '+digest(checked)+'\n')
    build('legacy6')
    shutil.copyfile(d/'legacy6-incompatible.log',e/'raw/legacy6-incompatible.log')

if __name__=='__main__':main()
