"""Ordinary Go only. Compare specialization and short-key packing on equal input lengths."""
from pathlib import Path
from summary import need, read
import subprocess, tempfile, shutil
e=Path(__file__).resolve().parent

def modify(source,variant):
    from entry_words import modify as packing
    from fold import specialize
    if variant=='loopFold':return specialize(source,False)
    if variant=='loopPacked':return packing(source,"groupPrefix")
    if variant!='loopRows':raise ValueError(variant)
    result=packing(source,'cachedWords')
    for kind,args in [('measure','maps,pair'),('encode','buf,w,maps,pair')]:
        i=result.index('\n',result.index('func '+kind+'MapList('))
        result=result[:i]+"""
        if md.fast==mapFastStrStr && md.inList && pair!=nil{
            return """+kind+'AttributeRows(md,'+args+""")
        }"""+result[i:]
    return result+'\n'+(e/'cases/rowpair.go.txt').read_text()

def compile_lab():
    from create import build,d
    cases=['accepted','loopFold','loopPacked','loopRows']
    for v in cases:
        if v!='accepted':
            root=d/v
            if not root.exists():shutil.copytree(d/'accepted',root)
            loc=Path('internal/jit/codec/enc_runtime.go')
            (root/loc).write_text(modify((d/'accepted'/loc).read_text(),v))
            subprocess.run(['gofmt','-w',root/loc],check=True)
        build(v)
        logs=e/'raw/stock-unit'
        logs.mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory() as td:
            repo=Path(td)/v
            shutil.copytree(d/v,repo)
            for f in ('group_fold_test.go','short_keys_test.go','stock_rows_test.go'):
                shutil.copyfile(e/'extra'/f,repo/'internal/jit/codec'/f)
            with (logs/(v+'.log')).open('w') as out:
                subprocess.run(['go','test','-mod=readonly','-gcflags=all=-d=checkptr=2','-count=1','-v',
                    '-run','^Test(GroupFold|ShortKeyRoundTrip|MapList|StockRows)','./internal/jit/codec'],
                    cwd=repo,stdout=out,stderr=subprocess.STDOUT,check=True)
        for shape in ('long','volume'):
            name=shape+v[0].upper()+v[1:]
            repo=d/name
            if not repo.exists():
                shutil.copytree(d/v,repo)
                if shape=='long':
                    f=repo/'tests/synthetic_data_test.go'
                    text=f.read_text()
                    term='fmt.Sprintf("k%03d", k): token,'
                    need(text.count(term)==1,v)
                    f.write_text(text.replace(term,'fmt.Sprintf("fld_%03d", k): token[3:],'))
                else:subprocess.run(['git','apply','--whitespace=error',e/'geometry.patch'],cwd=repo,check=True)
            build(name)

def matching(short,long):
    left,a=read(short)
    right,b=read(long)
    for key in ['seeds','profiles','config','rounds','scale','ops']:
        need(left[key]==right[key],key)
    result=[]
    for profile,batches in a.items():
        for seed,(m,_,_) in batches.items():
            original=m['info']
            changed=b[profile][seed][0]['info']
            for key in ['Count','Input','Encoded','Edited','InputP50','InputP95','InputP99','ByType','ByService']:
                need(original[key]==changed[key],(profile,seed,key,original[key],changed[key]))
            need(original['Digests']!=changed['Digests'],(profile,seed,'unchanged'))
            result.append(dict(profile=profile,seed=seed,n=original['Count'],input_B=original['Input'],edited_B=original['Edited'],
                               short=original['Digests'][0],long=changed['Digests'][0]))
    return result

if __name__=='__main__':compile_lab()
