"""Observe supported encoding calls with no space, or bounded pool slots that can miss."""
from create import *
from append_lab import patch as validate_append

def patch(repo, space, use_append):
    src=repo/'tests/synthetic_mix_test.go'
    if use_append:validate_append(repo)
    s=src.read_text().replace('type simWorker struct {','''type simWorker struct {
        slot int
        scratch [8][]byte
        pending [8][]byte
    ''')
    assert s.count('w.buf = make([]byte, t.max)')==1
    s=s.replace('w.buf = make([]byte, t.max)','for j:=range w.scratch{w.scratch[j]=make([]byte,0,'+str(space)+')}' if space else '// Leave all eight slots nil.')
    a=s.index('func (w *simWorker) encode(')
    b=s.index('func (w *simWorker) do(',a)
    direct='''
        n:=frugal.EncodedSize(obj)
        if n>cap(buf){buf=make([]byte,n)}else{buf=buf[:n]}
        k,err:=frugal.EncodeObject(buf,nil,obj)
        if err!=nil||k!=n||n!=want{panic(fmt.Sprintf("encode %d/%d: %v",k,want,err))}
    '''
    append='''
        buf,err:=frugal.AppendObject(buf,obj)
        if err!=nil||len(buf)!=want{panic(fmt.Sprintf("append %d/%d: %v",len(buf),want,err))}
    '''
    code='''
    func (w *simWorker) encode(obj any, want int) int {
        pos:=w.slot%len(w.scratch)
        w.slot++
        buf:=w.scratch[pos]
        WRITE
        w.pending[pos]=buf
        return len(buf)
    }
    '''
    src.write_text(s[:a]+code.replace('WRITE',append if use_append else direct)+s[b:])
    shutil.copyfile(e/'extra/buffers_test.go',src.with_name('synthetic_buffers_test.go'))
    subprocess.run(['gofmt','-w',src],check=True)

def variant(alias,space,app,src='accepted'):
    root=d/alias
    if not root.exists():
        shutil.copytree(d/src,root)
        patch(root,space,app)
    build(alias)
    out=e/'raw/buffer-check'
    out.mkdir(exist_ok=True)
    check=d/(alias+'-check.log')
    assert '--- PASS: TestSyntheticOutputBuffers ' in check.read_text()
    shutil.copyfile(check,out/(alias+'.log'))

if __name__=='__main__':
    for alias,n,a in [('sizeNil',0,False),('appendNil',0,True),('size1K',1024,False),('append1K',1024,True)]:
        variant(alias,n,a)
