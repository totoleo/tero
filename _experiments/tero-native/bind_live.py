from create import *
import csv, tempfile
dest=e/'raw'/os.environ.get('BIND_OUTPUT','bind-live')
dest.mkdir(exist_ok=False)
with (dest/'measure.csv').open('w') as f:
    print("version,round,name_len,action,live_B",file=f)
    for v in sys.argv[1:]:
        with tempfile.TemporaryDirectory(dir=d) as p:
            root=Path(p)/v
            shutil.copytree(d/v,root)
            shutil.copyfile(e/'extra/binding_test.go',root/'tests/binding_test.go')
            env=dict(os.environ,FRUGAL_NO_JIT="0",FRUGAL_CONTRACT_BACKEND="jit")
            subprocess.run(['go','test','-c','-mod=readonly','-o',root/'heap.test','archetypes_test.go','api_contract_test.go',
                            'synthetic_data_test.go','synthetic_mix_test.go','binding_test.go'],cwd=root/'tests',env=env,check=True)
            for j in range(3):
                env['GOMAXPROCS']='1'
                c=subprocess.run([root/'heap.test','-test.v','-test.run','^Test(APIContract_Backend|Binding)$'],
                                 cwd=root/'tests',env=env,check=True,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True)
                (dest/(v+str(j)+'.log')).write_text(c.stdout)
                assert 'PASS: TestAPIContract_Backend' in c.stdout and 'PASS: TestBinding' in c.stdout
                assert c.stdout.count('BIND,')==10
                for s in c.stdout.splitlines():
                    if s.startswith('BIND,'):print(v,j,s[5:],sep=',',file=f,flush=True)
            print('heap verified',v,flush=True)
