"""Recompute decoder selection, byte share and measured gains from paired policy batches."""
from summary import read,write,need,Path
from statistics import median
import csv
E=Path(__file__).resolve().parent
def compute(folder):
    plan,data=read(folder)
    baseline,candidate=plan["versions"].split(',')
    with (folder/"gains.csv").open() as fd:
        gains={(r['profile'],r['op']):r for r in csv.DictReader(fd)}
    rows=[]
    for family in ('Fleet','Plus5','Plus20'):
        choices=[name for name in data if name.startswith(family)]
        for profile in choices:
            rule=profile[len(family):]
            number=ninput=0
            bits=total=0
            for seed,(m,obs,tail) in data[profile].items():
                info=m['info']
                master=data[family+'R0'][seed][0]['info']
                for k in ('Count','Input','Encoded','Edited','Digests','ByType','ByService','InputP99'):
                    need(info[k]==master[k],(profile,seed,k))
                assigned=info["Loan"]
                need(sum((info.get("LoanKinds") or {}).values())==assigned and len(info['LoanHash'][0])==64,(profile,seed))
                target={'OnlyNested':info["ByService"].get('Nested',[0])[0],
                        'EscapeNested':info['Count']-info['ByService'].get('Nested',[0])[0],
                        'OnlyGroups':sum(info['ByType'].get(k,[0])[0] for k in ('GroupedMaps','TenLists'))}
                count=target[rule] if rule in target else info['Count']*int(rule[1:])//100
                need(assigned==count,(profile,seed,assigned,count))
                if rule=='OnlyGroups':
                    need(set(info["LoanKinds"])=={"GroupedMaps","TenLists"},profile)
                if rule=='EscapeNested':
                    need(not (set(info["LoanKinds"]) & {"GroupedMaps","TenLists","ShortI32"}),profile)
                number+=assigned
                total+=info["Count"]
                bits+=info["LoanBytes"]
                ninput+=info["Input"]
            for op in plan["ops"]:
                g=gains[profile,op]
                need(g['base']==baseline and g['candidate']==candidate,profile)
                rows.append(dict(profile=profile,family=family,policy=rule,op=op,
                                 reuse_pct=100*number/total,reuse_input_pct=100*bits/ninput,
                                 gain=float(g["wall_gain"]),low=float(g["wall_low"]),high=float(g["wall_high"]),
                                 wins=int(g["wall_wins"]),seeds_won=int(g["wall_seed_wins"])))
    return rows

if __name__=='__main__':
    label=E/'raw/policy'
    write(label/'ownership.csv',compute(label))

