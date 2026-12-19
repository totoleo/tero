"""Simulate a stopped writer in a scratch copy of one smoke run."""
from pathlib import Path
import json,shutil,sys,subprocess,tempfile

def require(ok, message):
    if not ok:raise ValueError(message)

def verify(root):
    options=json.loads((root/'experiment.json').read_text())
    require(options['smoke'] and options['candidate'] in ('guard','count','width','deep','payload','empty','combined','ready','guarded','counted'),'candidate smoke test only')
    with tempfile.TemporaryDirectory() as tmp:
        directory=Path(tmp)/'continued'
        directory.mkdir()
        shutil.copyfile(root/'plan.json',directory/'plan.json')
        paths=sorted(root.glob('*.jsonl'))
        require(len(paths)>1,'requires two or more profiles')
        kept=paths[:-1]
        for file in kept:shutil.copyfile(file,directory/file.name)
        progress=paths[-1]
        fragment=b''.join(progress.read_bytes().splitlines(keepends=True)[:3])
        (directory/progress.with_suffix('.part').name).write_bytes(fragment)
        args=[sys.executable,'-B','simulate.py',str(directory),'--resume']
        for k,value in options.items():
            if k in ('aliases','heads','config_only') or value is False:continue
            args.append('--'+k.replace('_','-'))
            if value is not True:args.append(str(value))
        def call(arguments,ok):
            reply=subprocess.run(arguments,capture_output=True,text=True)
            require((reply.returncode==0)==ok,reply.stderr[-1200:])
            return reply.stdout+reply.stderr
        def snapshot():
            return {p.name:p.read_bytes() for p in directory.iterdir()}
        before=snapshot()
        declined=call([*args,'--batch',str(options['batch']+1)],False)
        require('与原记录不符' in declined and snapshot()==before,'wrong plan modified directory')
        if options['candidate'] in ('deep','width','payload','empty'):
            other='width' if options['candidate']!='width' else 'deep'
            declined=call([*args,'--candidate',other],False)
            require('与原记录不符' in declined and snapshot()==before,'configuration mismatch encoder')
            print('PASS configuration mismatch rejected encoder')
        if options['candidate']=='count':
            for k,v in [('--candidate','guard'),('--unknown','tail')]:
                if k=='--unknown' and options.get('unknown')!='front':continue
                declined=call([*args,k,v],False)
                require('与原记录不符' in declined and snapshot()==before,'configuration mismatch '+k)
                print('PASS configuration mismatch rejected',k)
        if 'list_run' in options:
            declined=call([*args,'--list-run',str(0 if options['list_run'] else 1)],False)
            require('与原记录不符' in declined and snapshot()==before,'configuration mismatch --list-run')
            print('PASS configuration mismatch rejected --list-run')
        if 'buffer' in options:
            declined=call([*args,'--buffer','hot'],False)
            require('与原记录不符' in declined and snapshot()==before,'configuration mismatch --buffer')
            print('PASS configuration mismatch rejected --buffer')
        passed=call(args,True)
        require(passed.count('keep ')==len(kept) and passed.count('start ')==1,'incorrect schedule')
        for file in kept:require(file.read_bytes()==(directory/file.name).read_bytes(),file)
        partial=list(directory.glob('*.interrupted-*'))
        require(len(partial)==1 and partial[0].read_bytes()==fragment,'interrupted bytes lost')
        check=[sys.executable,'-B','check_cli.py',str(directory)]
        call(check,True)
        saved=snapshot()
        require('已有完整报告' in call(args,False) and saved==snapshot(),'completed output overwritten')
        print('PASS resume',len(kept),'unchanged batches, 1 new batch, wrong plan and completed output rejected')

if __name__=='__main__':verify(Path(sys.argv[1]).resolve())
