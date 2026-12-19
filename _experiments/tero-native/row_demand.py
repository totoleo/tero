"""Same fields in different orders. Compare four row-recovery budgets."""
from pathlib import Path
import argparse,json,os,shutil,subprocess,sys
import holdout,signal_rows,rightsize
from rightsize import sub
from summary import need,read
from run import COST

lab=Path(__file__).resolve().parent
versions=['revised','peekRows','scaledRows','countRows']
families=signal_rows.families
seeds=[46663,48109,50441,52009]
shapes=[f+t for f in families for t in ['Tail','Front']]+[
    'GroupsEven','TenEven','OneI32Even','GroupsWide','TenWide','OneI32Wide',
    'OneI32Varied','Plus20Drift','Plan10','Long']

def config():
    c=holdout.config()
    c['profiles']['Long']=json.loads((lab/'bench/binding.json').read_text())['profiles']['Long']
    for f in families:
        for t in ['Tail','Front']:
            c['profiles'][f+t]=dict(c['profiles'][f+'Even'])
            COST[f+t]=COST[f]
    for name in ['Plus20Drift','Plan10']:COST[name]=COST['Plus20']
    need(set(shapes)<=set(c['profiles']),set(shapes)-set(c['profiles']))
    return c

def prototype(root):
    codec=root/'internal/jit/codec'
    r,m,f,g=(codec/('dec_'+n+'.go') for n in ['reuse','reuse_rows','reuse_leaf_rows','runtime'])
    shutil.copyfile(root.parent/'revised/internal/jit/codec/dec_runtime.go',g)
    body=sub(r.read_text(),'type reuseStash struct {','type reuseStash struct {\n pending rowRequest')
    body=sub(body,'func (s *reuseStash) wipe() {','''func (s *reuseStash) wipe() {
    if s.pending.data.data!=nil{s.pending=rowRequest{}}''')
    body=sub(body,'type reusePlan struct {','type reusePlan struct {\n byCount bool')
    body=sub(body,'plan.leafRows = hasLeafRows(plan)','plan.leafRows = hasLeafRows(plan)\n plan.byCount=countAtHeader(plan)')
    body=sub(body,'stash.leafRows = plan.leafRows','''stash.leafRows = plan.leafRows
    if plan.byCount{
        stash.holdRows(&plan.fields[0],root)
        zeroStruct(plan,root)
        return
    }''')
    body=sub(body,'if !stash.skipRows && depth+1 < maxHarvestDepth {',
             'if !stash.skipRows && stash.renewGroup != renewEveryGroup && depth+1 < maxHarvestDepth {')
    body=sub(body,'if visits >= maxStashSlices ||',
             'if (stash.pending.field!=nil && visits>=stash.pending.limit) || visits >= maxStashSlices ||')
    r.write_text(body)

    body=sub(m.read_text(),'// Bound the number of rows visited, including those we retire.','''r.harvestPrefix(s,data,n,capacity,depth,-1)
}

// limit < 0 is the ordinary path. Follow equal singleton lists just until
// the first branching level. Release the whole visible suffix as before.
func (r *reuseRow) harvestPrefix(s *reuseStash, data unsafe.Pointer, n, capacity, depth, limit int) {
    // Bound the number of rows visited, including those we retire.''')
    body=sub(body,'for _, ch := range children {','''if limit==1 && n==1 && r.next.next!=nil && children[0].len>0 {
            s.pending=rowRequest{row:r.next, data:children[0],depth:depth+1}
            clearSlice(children)
            return
        }
        visit:=children
        if limit>=0 && limit<len(visit){visit=visit[:limit]}
        for _, ch := range visit {''')
    m.write_text(body)

    body=sub(f.read_text(),'if raw == nil || !s.markSeen(raw) {','''recoverLeafField(f,raw,s)
}

func recoverLeafField(f *reuseField,raw unsafe.Pointer,s *reuseStash) {
    if raw == nil || !s.markSeen(raw) {''')
    body=sub(body,'if len(m) <= maxStashSlices {','if len(m) <= maxStashSlices && s.renewGroup != renewEveryGroup {')
    body=sub(body,'for _, row := range m {','''visits:=0
        for _, row := range m {
            if s.pending.field!=nil && visits>=s.pending.limit{break}
            visits++''')
    f.write_text(body+'\n'+(lab/'cases/row_demand.go.txt').read_text())

    body=sub(g.read_text(),'// Fast monomorphic SwissMap-native paths!','''if stash!=nil && stash.pending.field!=nil {stash.supplyMap(md.rtKey,cnt)}
    // Fast monomorphic SwissMap-native paths!''')
    body=sub(body,'elemBase, capN = stash.popSlice(sd.elemKey, cnt)','''if stash.pending.row!=nil{stash.supplyList(sd.elemKey,cnt)}
        elemBase, capN = stash.popSlice(sd.elemKey, cnt)''')
    g.write_text(body)
    shutil.copyfile(lab/'extra/row_demand_test.go',codec/'reuse_demand_test.go')
    subprocess.run(['gofmt','-w',r,m,f,g],check=True)

def prepare(d):
    from snapshot import files,digest
    from harness import inputs
    source=holdout.restore(d,lab/'row-guard.patch')
    for name in versions[1:]:
        shutil.copytree(d/('revised' if name=='peekRows' else 'accepted'),d/name)
    signal_rows.prototype(d/'peekRows')
    rightsize.patch(d/'scaledRows','proportional')
    prototype(d/'countRows')
    proof={}
    conversion=(lab/'cases/row_order.go.txt').read_text()
    for name in versions:
        runner=d/name/'tests/synthetic_data_test.go'
        k='hash := sha256.New()'
        runner.write_text(sub(runner.read_text(),k,conversion+'\n'+k))
        subprocess.run(['gofmt','-w',runner],check=True)
        tree=files(d/name)
        lib={k:v for k,v in tree.items() if not k.startswith(('docs/','tests/'))}
        proof[name]=dict(complete=digest(tree),library=digest(lib),harness=digest(inputs(tree)))
    need(proof['revised']['library']==source['revised']['library'],'changed comparator')
    need(len({r['harness'] for r in proof.values()})==1,'test harness')
    need(len({r['library'] for r in proof.values()})==4,'library variants')
    return proof


def order_log(log):
    lines=log.read_text().splitlines()
    need('PASS' in lines and any(x.startswith('--- PASS: TestRowOrder ') for x in lines),log)
    out={}
    for line in lines:
        if not line.startswith('MOVE '):continue
        _,f,sd,added,large,left,right=line.split()
        n=int(added)
        key=f,int(sd)
        need(key not in out and f in families and key[1] in seeds and n==(320 if f=='Plus20' else 1600)
             and int(large)==n//2 and left!=right and len(left)==len(right)==64,line)
        out[key]=n,left,right
    need(len(out)==len(seeds)*len(families),log)
    return out

def check_states(folder):
    import states,boundary
    for tag,read_log in [('continuous',states.result),('boundary',boundary.result)]:
        cohorts=[read_log(folder/tag/(name+'.log')) for name in ['release8','scaledRows','countRows']]
        need(cohorts[0]==cohorts[1]==cohorts[2],tag)
    check_unit(folder/'checkptr.log')

def check_unit(path):
    lines=path.read_text().splitlines()
    need('PASS' in lines and all(any(x.startswith('--- PASS: TestReuseDemand'+t+' ') for x in lines)
        for t in ['','VisitLimit','Overlap']),path)

def inspect(d,folder,plan):
    log=folder/'order.log'
    if not log.exists():
        cfg=d/'order.json'
        cfg.write_text(json.dumps(plan['config']))
        work=d/'probe'
        shutil.copytree(d/'revised',work)
        shutil.copyfile(lab/'extra/row_order_test.go',work/'tests/row_order_test.go')
        cmd=['go','test','-mod=readonly','-count=1','-v','-run','^TestRowOrder$',
             'archetypes_test.go','api_contract_test.go','synthetic_data_test.go','synthetic_mix_test.go','row_order_test.go']
        with (d/'order.log').open('x') as output:
            ret=subprocess.run(cmd,cwd=work/'tests',env=dict(os.environ,TERO_MIX_CONFIG=str(cfg)),
                               stdout=output,stderr=subprocess.STDOUT)
        if ret.returncode:print((d/'order.log').read_text()[-1600:],flush=True)
        ret.check_returncode()
        order_log(d/'order.log')
        shutil.copyfile(d/'order.log',log)
    order_log(log)
    if not (folder/'checkptr.log').is_file():
        cmd=['go','test','-mod=readonly','-count=1','-v','-gcflags=all=-d=checkptr=2','-run',
             '^TestReuse(Demand|Rows|Leaf)','./internal/jit/codec']
        with (d/'checkptr.log').open('x') as output:
            ret=subprocess.run(cmd,cwd=d/'countRows',stdout=output,stderr=subprocess.STDOUT)
        if ret.returncode:print((d/'checkptr.log').read_text()[-3000:],flush=True)
        ret.check_returncode()
        check_unit(d/'checkptr.log')
        shutil.copyfile(d/'checkptr.log',folder/'checkptr.log')
    check_unit(folder/'checkptr.log')
    if plan['smoke']:return
    for tag,command in [('continuous',['states.py','--checkptr']),('boundary',['boundary.py'])]:
        if not (folder/tag).exists():
            subprocess.run([sys.executable,'-B',lab/command[0],*command[1:],d/tag,d/'release8',d/'scaledRows',d/'countRows'],check=True)
            shutil.copytree(d/tag,folder/tag)
    check_states(folder)

def verify(folder):
    p,data=read(folder)
    need(p['versions'].split(',')==versions and p['config']==config() and p['ops']==['Reuse','ReuseEdit'],folder)
    check_unit(folder/'countRows-unit.log')
    check_unit(folder/'checkptr.log')
    for name in versions:
        unit=(folder/(name+'-unit.log')).read_text().splitlines()
        need('PASS' in unit and any(x.startswith('--- PASS: TestReuseRowsStorage ') for x in unit),name)
    if not p['smoke']:
        need(p['profiles'].split(',')==shapes and p['rounds']==6 and p['scale']==4 and
             p['seeds']==','.join(map(str,seeds)),folder)
        check_states(folder)
    pairs=0
    for (family,seed),(n,a,b) in order_log(folder/'order.log').items():
        if family+'Tail' not in data or seed not in data[family+'Tail']:continue
        x,y=[data[family+t][seed][0]['info'] for t in ['Tail','Front']]
        need(x['Digests']==[a] and y['Digests']==[b] and x['Evolved']==n,(family,seed))
        for k in ('Count','Keys','ByType','ByService','InputP50','InputP95','InputP99','Encoded','Edited','Input','Evolved'):
            need(x[k]==y[k],(family,seed,k))
        pairs+=1
    need(pairs==(1 if p['smoke'] else 16),folder)
    return pairs

if __name__=='__main__':
    from guard_parts import bench
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('out',type=Path)
    p.add_argument('--cpu',type=int,default=min(os.sched_getaffinity(0)))
    p.add_argument('--smoke',action='store_true')
    p.add_argument('--resume',action='store_true')
    a=p.parse_args()
    if a.cpu not in os.sched_getaffinity(0):p.error('invalid CPU')
    bench(a.out.resolve(),a.cpu,a.smoke,a.resume,versions=versions,shapes=shapes,seeds=seeds,
          config=config,prepare=prepare,inspect=inspect,smoke_count=2,scale=4)
    print('PASS matched field orders and count-driven reuse',verify(a.out))

