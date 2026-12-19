"""Maintainer tool. Re-export the local commits and two unmerged experiments."""
import difflib
import json
from create import d,e,os,subprocess,Path

root=Path(os.environ['R'])
base="64e56ed"
heads=["fix/tero-decoder-storage","fix/tero-reuse-safety","perf/tero-small-maps","perf/tero-deep-reuse","perf/tero-eager-rows","test/tero-variable-rows","test/tero-synthetic-only"]

def git(*argv):
    return subprocess.check_output(['git',*argv],cwd=root)

def export():
    sha={h:git("rev-parse",h).decode().strip() for h in heads}
    sha["PR8"]=git("rev-parse",base).decode().strip()
    (e/"heads.json").write_text(json.dumps(sha,indent=2)+'\n')
    git("bundle","create",e/"tero.bundle",*heads,"^"+base)
    for name,h,sub in [
        ("safety.patch",heads[1],["internal"]),
        ("review-code.patch",heads[3],["internal"]),
        ("review.patch",heads[3],[]),
        ("eager-code.patch",heads[4],["internal"]),
        ("eager.patch",heads[4],[]),
        ("complete.patch",heads[5],[]),
        ("synthetic-only.patch",heads[6],[]),
    ]:
        (e/name).write_bytes(git("diff","--binary",base,h,"--",*sub))
    (e/"geometry.patch").write_bytes(git("diff","--binary",heads[4],heads[5]))
    (e/"16-geometry.patch").write_bytes(git("format-patch","-1","--stdout",heads[5]))
    labels=['nonwire','nested-map-rows','apache-interop','reuse-edit',
            'bound-rows','leaf-reuse','retire-maps','fresh-rows','spread-renewal','row-lifetime']
    folder=e/"next"
    folder.mkdir(exist_ok=True)
    commits=git("rev-list","--reverse","ab77d87.."+heads[4]).decode().split()
    assert commits[3]==sha[heads[3]] and len(commits)==len(labels)
    for idx,(label,h) in enumerate(zip(labels,commits),5):
        (folder/("%02d-%s.patch"%(idx,label))).write_bytes(git("format-patch","-1","--stdout",h))
    name="internal/jit/codec/dec_runtime.go"
    source=(d/"native"/name).read_text()
    assert source==git("show","ab77d87:"+name).decode()
    test="internal/jit/codec/prefix_test.go"
    body=(e/"extra/prefix_test.go").read_text()
    copyright=source[source.index('/*'):source.index('package codec')]
    if 'Copyright' not in body:body=body.replace('package codec',copyright+'package codec')
    with (e/"lab-string-prefix.patch").open('w') as f:
        for path,old,new in [(name,source,(d/"wipe64"/name).read_text()),(test,"",body)]:
            f.write(f'diff --git a/{path} b/{path}\n')
            if not old:f.write('new file mode 100644\n')
            f.writelines(difflib.unified_diff(old.splitlines(True),new.splitlines(True),
                        fromfile="a/"+path if old else "/dev/null",tofile="b/"+path))
    print(sha)
if __name__=='__main__': export()

