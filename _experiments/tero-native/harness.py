"""Verify and align the registration list of the named Go benchmark for fresh runs."""
from pathlib import Path
from hashlib import sha256

key='tests/synthetic_mix_test.go'
old=b'for _, op := range []string{"Encode", "Decode", "Reuse", "EditWrite"} {'
new=b'for _, op := range []string{"Encode", "Decode", "Reuse", "EditWrite", "ReuseEdit"} {'

def aligned(source):
    if source.count(old)+source.count(new)!=1:raise ValueError("Unrecognized benchmark menu")
    if old in source and source.index(old)<source.index(b'func BenchmarkSyntheticMix('):
        raise ValueError("Unexpected change outside benchmark registration")
    return source.replace(old,new)

def inputs(data):
    # Mirrors the exact file list in create.build. No other package test file participates.
    return {k:v for k,v in data.items() if (k.startswith('tests/synthetic_') and k.endswith('test.go')) or
            k in ('tests/synthetic_mix.json','tests/archetypes_test.go','tests/api_contract_test.go',
                  'tests/simlab_linux_test.go','tests/rpclab_linux_test.go')}

def equal(left,right):
    a=inputs(left)
    b=inputs(right)
    original=(sha256(a[key]).hexdigest(),sha256(b[key]).hexdigest())
    a[key]=aligned(a[key])
    b[key]=aligned(b[key])
    if a!=b:raise ValueError(('different timed harness',sorted(k for k in set(a)|set(b) if a.get(k)!=b.get(k))))
    return a,original

def align(root):
    from snapshot import files,digest
    a,b=(Path(root)/v for v in ('release8','accepted'))
    expected,old_hash=equal(files(a),files(b))
    for base in [a,b]:
        if (base/key).read_bytes()!=expected[key]:(base/key).write_bytes(expected[key])
        if inputs(files(base))!=expected:raise ValueError('alignment failed')
    return dict(before=old_hash,aligned=digest(expected))

