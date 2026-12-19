#!/usr/bin/env python3
"""Build a temporary, pinned read-only Tero probe. Never modify Go or the repository."""
import argparse
from hashlib import sha256
import json
from pathlib import Path
import subprocess

HERE = Path(__file__).resolve().parent
SOURCES = ('internal/runtime/maps/map.go','internal/runtime/maps/group.go','internal/abi/map.go')
ALLOWED = {
    'go1.26.12':(
        'cec1f588f261caf8fe4a9b310fae11abcc162d5c975be21d243f9ce727151432',
        'cd99fe64dc1c3aa3a80516a070e6826afc424ddb11e883cd9dd761a2d5570aef',
        'e3b5f05fab86b2002ea4884f998e32b84093e8569bc68d9976d59faa1e80c554'),
    'go1.27.5':(
        'db25c2600bef3dc809cb4d0a09d31a93867a104ea234ec2b085cb6c1ec60197d',
        'd182d037f6dd8c78436feff4f33495f14a0237b8bd275608f42a9279ae854916',
        '39edc7935b336065e2702a2f5c35a375e0cf6297b31e531d7928fe655dd03e77'),
}
ENC_SHA = '539ee074e730e28334636cd18201d092fd1ca9d2aeeec152c1ea4d20d2cec05f'
ENABLED = 'gc && linux && (amd64 || arm64) && !race && !msan && !asan && go1.26 && !go1.28'
DISABLED = '!gc || !linux || (!amd64 && !arm64) || race || msan || asan || !go1.26 || go1.28'

def checked(path, expected):
    if sha256(path.read_bytes()).hexdigest()!=expected:
        raise SystemExit('Unreviewed source file: '+str(path))

def overlay(repo, dest, tests=False):
    repo=repo.resolve()
    dest=dest.resolve()
    env=json.loads(subprocess.check_output(['go','env','-json','GOROOT','GOVERSION','GOARCH','GOOS','GOEXPERIMENT','GOFLAGS'],cwd=repo,text=True))
    if env['GOOS']!='linux' or env['GOARCH'] not in ('amd64','arm64') or env['GOVERSION'] not in ALLOWED or env['GOEXPERIMENT'] or '-overlay' in env['GOFLAGS']:
        raise SystemExit('Unsupported toolchain, environment or target. Use the regular build without this overlay.')
    go=Path(env['GOROOT']).resolve()
    if any(x==dest or x in dest.parents for x in (go,repo)):
        raise SystemExit('Use a new temporary directory outside Go and Tero.')
    for filename,digest in zip(SOURCES,ALLOWED[env['GOVERSION']]):
        checked(go/'src'/filename,digest)
    codec=repo/'internal/jit/codec'
    path=codec/'enc_runtime.go'
    checked(path,ENC_SHA)
    source=path.read_text()
    for func,body in [
        ('measureMapWithPair','''
    if md.fast==mapFastStrStr {
        m:=*(*map[string]string)(unsafe.Pointer(&rawMap))
        if n,ok:=measureSmallStrings(m);ok {return n,nil}
    }
    return teroFallbackMeasureMap(md,rawMap,pair)
}
'''),
        ('encodeMapWithPair','''
    if md.fast==mapFastStrStr {
        m:=*(*map[string]string)(unsafe.Pointer(&rawMap))
        if n,err,ok:=writeSmallStrings(buf,m);ok {return n,err}
    }
    return teroFallbackEncodeMap(md,buf,w,rawMap,pair)
}
''')]:
        a=source.index('func '+func+'(')
        b=source.index('\n',a)
        sig=source[a:b]
        fallback='teroFallback'+('MeasureMap' if func.startswith('measure') else 'EncodeMap')
        source=source[:b]+body+'\n'+sig.replace(func,fallback)+source[b:]
    contents={path:source}
    for folder,name in ((go/'src/internal/runtime/maps','runtime'),(go/'src/maps','maps'),(codec,'codec')):
        contents[folder/'tero_group_probe.go']='//go:build '+ENABLED+'\n\n'+(HERE/(name+'.go.txt')).read_text()
    contents[codec/'tero_group_disabled.go']='//go:build '+DISABLED+'''

package codec
func measureSmallStrings(map[string]string)(int,bool){return 0,false}
func writeSmallStrings([]byte,map[string]string)(int,error,bool){return 0,nil,false}
'''
    if tests: contents[codec/'group_probe_test.go']=(HERE/'read_test.go.txt').read_text()
    dest.mkdir(parents=True,exist_ok=False)
    out={}
    for i,(target,body) in enumerate(contents.items()):
        if target!=path and target.exists():raise SystemExit('Name collision: '+str(target))
        filename=dest/(str(i)+'_'+target.name)
        filename.write_text(body)
        subprocess.run([go/'bin/gofmt','-w',filename],check=True)
        out[str(target)]=str(filename)
    result=dest/'overlay.json'
    result.write_text(json.dumps({'Replace':out},indent=2)+'\n')
    return result

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('repo',type=Path,help='local Tero module root')
    p.add_argument('dest',type=Path,help='new temporary directory')
    p.add_argument('--tests',action='store_true',help='also overlay the read-only map tests')
    args=p.parse_args()
    print(overlay(args.repo,args.dest,args.tests))
