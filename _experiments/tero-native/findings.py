"""Generate tables from paired measurements, without importing any toolchain or build scripts."""
from functools import lru_cache
from pathlib import Path
from report import read
from summary import need
import json
E=Path(__file__).resolve().parent
raw=E/'raw'
mixed=('Fleet','Plus5','Plus20')
shapes=('Groups','Ten','OneI32')
families=mixed+shapes
ops=('Encode','Decode','Reuse','EditWrite','ReuseEdit')
opname=dict(zip(ops,['编码','普通解码','复用解码','普通读改写','复用读改写']))
opname.update(Server='服务端',Client='客户端')
@lru_cache(None)
def records(exp,sheet):
    return read(raw/exp/(sheet+'.csv'))
def get(exp,sheet='gains',**params):
    result=[row for row in records(exp,sheet) if all(row[k]==v for k,v in params.items())]
    need(len(result)==1,(exp,sheet,params,len(result)))
    return result[0]
def gain(exp,profile,op='Reuse',pair=None):
    params=dict(profile=profile,op=op)
    if pair:params.update(base=pair[0],candidate=pair[1])
    return get(exp,**params)
def show(g,ci=False):
    text=f"{g['wall_gain']:.3f}×"
    if ci:
        text+=f" [{g['wall_low']:.3f}, {g['wall_high']:.3f}]"
    return text
def fmt(exp,k,op='Reuse',pair=None,ci=False):
    return show(gain(exp,k,op,pair),ci)
def info(exp,k,v,op='Reuse'):
    return get(exp,'stats',profile=k,op=op,version=v)
def measured(exp,k,op='Reuse',pair=('release8','accepted')):
    a,b=(info(exp,k,v,op) for v in pair)
    return [show(gain(exp,k,op,pair),True),f"{a['msg_s']:,.0f} → {b['msg_s']:,.0f}",
            f"{a['B']:,.0f} → {b['B']:,.0f}",f"{a['allocs']:,.2f} → {b['allocs']:,.2f}"]
def build():
    lines=[]
    def text(s):lines.extend([s,''])
    def table(headers,rows):
        lines.append('| '+' | '.join(headers)+' |')
        lines.append('|:---|'+'---:|'*(len(headers)-1))
        for vals in rows:
            need(len(vals)==len(headers),vals)
            lines.append('| '+' | '.join(str(x) for x in vals)+' |')
        lines.append('')
    def links(*keys):text(' · '.join(f'[{k} 原表](raw/{k}/gains.csv)' for k in keys))
    text('# Tero 在合成负载中的表现')
    text('下列倍率均为左侧版本耗时除以右侧版本耗时，逐对计算后取中位数。双方运行相同的操作，倍率大于 1 表示右侧更快。不同版本的绝对速度分别取中位数，两者相除可能与配对结果不同。除非另有说明，左侧为 PR #8 的 64e56ed，右侧为 b74890f，使用标准 Go 1.26.12，Linux amd64 单协程。')
    text('方括号给出中位数的非参数区间。在各对独立的假设下，按二项分布选取覆盖率至少 95% 的两端顺序统计量。同一种子的多轮共享输入和常驻进程，此处仅作为敏感性参考。未对大量探索性比较校正。区间跨 1 时应同时考虑无明显变化的可能。')
    text('## 12 个独立种子复测三种库实现')
    text('PR #8 为 64e56ed，按包长控制回收为 ea0bc37，按行数限制回收为 f85b805。后者在符合条件的单字段根对象上保留一个旧容器，解码读到合法的容器头后按本次需要访问旧行。仍受复用、别名与淘汰策略约束。两版均在调用返回前完成解码。')
    text('每批 1,600 条，10 种配方，12 个未用于筛选的种子。三种实现轮换全部六种先后次序。每个种子取 6 个配对比值的中位数，再对 12 个中位数排序。以下区间取第 3 和第 10 名，在独立同分布假设下覆盖中位数的概率至少为 96.14%。这比把同一输入的多轮当成独立样本更保守。两次编译使用相同输入，分开统计。没有对多重比较校正。')
    def validation(key,overview):
        ref,bylen,bycount='release8','revised','countRows'
        def cell(r):
            return f"{r['wall']:.3f}× [{r['lo']:.3f}, {r['hi']:.3f}]"
        for profile in json.loads((raw/key/'plan.json').read_text())['profiles'].split(','):
            for op in ops:
                if not overview and op not in ('Reuse','ReuseEdit'):continue
                pairs=[(ref,bylen),(ref,bycount),(bylen,bycount)]
                a,b,c=[get(key,'seed-summary',profile=profile,op=op,base=x,candidate=y) for x,y in pairs]
                if overview:
                    yield [profile+' '+opname[op],cell(a),cell(b),cell(c),f"{b['faster']:g}/12",f"{c['faster']:g}/12"]
                else:
                    yield [profile+' '+opname[op],
                           ' → '.join(f"{x:,.0f}" for x in (b['base_ns'],a['candidate_ns'],b['candidate_ns'])),
                           ' → '.join(f"{x:,.0f}" for x in (b['base_B'],a['candidate_B'],b['candidate_B'])),
                           ' → '.join(f"{x:.2f}" for x in (b['base_allocs'],a['candidate_allocs'],b['candidate_allocs'])),
                           f"{b['cpu']:.3f}×",f"{b['full']:.3f}×",f"{b['p99']:.3f}×"]
    for tool,label in [('go126','1.26.12'),('go127','1.27.5')]:
        key='replication/'+tool
        text('### Go '+label+' 吞吐和胜出批数')
        table(['配方和操作','按包长 ÷ PR #8','按行数 ÷ PR #8','按行数 ÷ 按包长','按行数胜 PR #8','按行数胜按包长'],validation(key,True))
        table(['配方和操作','ns/条','B/条','分配次数/条','CPU 比','含批后 GC 的 CPU 比','P99 比'],validation(key,False))
        text('三项绝对量均按 PR #8 → 按包长 → 按行数排列。后三项为 PR #8 耗时除以按行数版本的耗时。P99 单独计时，每批 6,400 条。每种配方的速度、内存和尾延迟仅适用于该合成负载。参见[种子级数据](raw/'+key+'/by-seed.csv)、[区间与先后顺序](raw/'+key+'/seed-summary.csv)及[逐轮对照](raw/'+key+'/gains.csv)。')
    text('## 输入变小时少回收旧行，能否改善长尾表现？')
    text('以下三方复核独立于后文的筛选。在 68a9f0e 的基础上，ea0bc37 记录每个目标最近一次输入长度，上限为 65,535 字节。输入缩小到不足一半或目标记录冲突时跳过旧行，不跳过解码。只有叶子行、当前行无法借用时，直接填入新对象。长度可能包括后续消息，只用作回收提示。代码保留原有的行数与别名检查。')
    first,original,new='release8','accepted','revised'
    text('每批 1,600 条。四个新种子，每个种子按三个版本的六种先后顺序轮换。原行复用的库代码与 b74890f 相同。下表两组候选分别与 PR #8 比，增量直接在同轮两个候选之间比较。未用两个独立中位数相除。复用和复用读改写的计时系数为 12。')
    def guard_table(key,op):
        for profile in json.loads((raw/key/'plan.json').read_text())['profiles'].split(','):
            a,b=[info(key,profile,v,op) for v in (first,new)]
            row=get('confirm','directions',compiler=key.split('/')[-1],profile=profile,op=op,base=first,candidate=new)
            direction={'unclear':'未定','faster':'一致加快','slower':'一致变慢'}[row['direction']]
            yield [profile,fmt(key,profile,op,(first,original)),fmt(key,profile,op,(first,new),True),
                   fmt(key,profile,op,(original,new),True),direction,
                   f"{a['msg_s']:,.0f} → {b['msg_s']:,.0f}",f"{a['allocs']:.1f} → {b['allocs']:.1f}",
                   f"{row['no_gc_base']:g} → {row['no_gc_candidate']:g}"]
    text('方向一列比较新方案和 PR #8。四个种子的中位数、两种先后顺序、总耗时比、CPU 比和配对区间须都在 1 的同侧。未定表示证据不足，仍应检查区间和退化幅度。无 GC 一列统计 24 个窗口中没有发生自动回收的个数。')
    text('原配方 Groups、Ten 与 OneI32 固定外层行数。Even、Varied、Wide、Skew 在 16 条同类消息里等字节重新分配包长。Skew 把内层表项集中到大表，OneI32 没有内层表，因此 OneI32Wide 和 OneI32Skew 是相同输入的独立计时。后缀 Block 只改变时间顺序，按 16 条同类消息组块后打乱。每个种子和消息族均核对逐帧哈希的多重集合。')
    text('Plan10 按 51%、28%、11%、10% 混合，嵌套输入含 80 条短结构体、48 条分组表和 32 条十层列表，采用 Varied，分块大小 8，10% 字段演进。比例与示例一致，种子与服务标签不同。Plus20Drift 的额外嵌套占 20%，使用 Wide、逐项换键、分块大小 8 和 20% 字段演进。两组都打散列表项的属性表大小。')
    for op in ('Reuse','ReuseEdit'):
        for env,gov in [('go126','Go 1.26.12'),('go127','Go 1.27.5')]:
            text('### '+gov+'　'+opname[op])
            table(['配方','原方案','新方案','新方案 ÷ 原方案','方向','条/秒','分配次数/条','无 GC 窗口数'],guard_table('confirm/'+env,op))
    text('### 完整编码和普通解码')
    text('Go 1.26.12。沿用相同输入、进程次序与轮数，计时系数为 8。下表统一为 PR #8 到 ea0bc37。读改写用独立的新对象。编码器源码在三方一致。')
    table(['配方和操作','吞吐倍率','条/秒','分配 B/条','分配次数/条'],
          ([f+' '+opname[o]]+measured('confirm/ordinary',f,o,(first,new)) for f in
            json.loads((raw/'confirm/ordinary/plan.json').read_text())['profiles'].split(',') for o in ('Encode','Decode','EditWrite')))
    text('### 比例相同，结果的生命周期不同')
    text('离线模拟器复测 51%、28%、11%、10% 的配方，四个种子均独立于上表。每个种子下的六种策略逐帧共用完全相同的输入。表内均用 PR #8 作基线。前两列比较相同的量长与写入方式，第三列两边都使用 AppendObject。')
    demo=read(E/'example/comparison.csv')
    def example(mode,op,base='release8',other='revised'):
        one=[r for r in demo if (r['strategy'],r['operation'],r['base'],r['candidate'])==(mode,op,base,other)]
        need(len(one)==1,(mode,op,base,other))
        return one[0]
    def band(r):
        return f"{r['gain']:.3f}× [{r['low']:.3f}, {r['high']:.3f}]"
    strategies={'R0':'全部独立','R50':'随机复用一半','R100':'全部复用','OnlyNested':'只复用额外嵌套',
                'OnlyGroups':'只复用分组表与十层列表','EscapeNested':'额外嵌套独立'}
    def examples():
        for k,label in strategies.items():
            row=example(k,'Reuse')
            yield [label,f"{row['reuse_pct']:.1f}% / {row['reuse_byte_pct']:.1f}%",band(row),band(example(k,'ReuseEdit')),
                   band(example(k,'ReuseEdit','append8','appendRevised'))]
    table(['生命周期','复用条数 / 字节占比','解码','读改写','追加读改写'],examples())
    text('两边采用量长写入时的完整编码为 '+band(example('-','Encode'))+'，两边都追加时为 '+band(example('-','Encode','append8','appendRevised'))+
         '。同一个 ea0bc37 版本内，从量长写入改为追加时为 '+band(example('-','Encode','revised','appendRevised'))+'。最后一个比值只用于评估现有接口的调用方式。')
    text('下表用 PR #8 单独采集的逐条耗时估算，只改进一类消息、其他成本都不变时的影响。逐个种子合并同组消息再取中位数。没有计入缓存与自动 GC 的连带变化。')
    def reach():
        for r in read(E/'example/leverage.csv'):
            if r['profile'] not in ('TrialR0','TrialR100') or r['version']!='release8' or r['family'] not in ('Nested','Lists'):continue
            if r['op']=='Encode' and r['profile']=='TrialR100':continue
            name=('编码' if r['op']=='Encode' else strategies[r['profile'][5:]]+('解码' if r['op']=='Reuse' else '读改写'))
            yield [name,'额外嵌套' if r['family']=='Nested' else '结构体列表',
                   f"{r['message_pct']:.1f}% / {r['byte_pct']:.1f}%",f"{r['time_pct']:.1f}% [{r['min_pct']:.1f}, {r['max_pct']:.1f}]",
                   f"{r['gain_2']:.2f}×",f"{r['gain_10']:.2f}×"]
    table(['操作','只改进这一类','条数 / 字节占比','抽样耗时占比与范围','局部 2× 时整批','局部 10× 时整批'],reach())
    text('[示例报告](example/result.html) · [离线配比页](recipe.html) · [实际调用对照](example/comparison.csv) · [各组耗时与估算](example/leverage.csv)')
    text('### 回收了多少，又用了多少')
    def harvest():
        for prof in ('GroupsEven','GroupsVaried','GroupsWide','GroupsSkew','TenWide','TenSkew','OneI32Varied','OneI32Wide'):
            name='slices' if prof.startswith('One') else 'maps'
            rows=[get('controls/guard-account','summary',version=v,op='Reuse',profile=prof,transition='total') for v in (original,new)]
            def value(n):return ' → '.join(f"{r[n]:,.0f}" for r in rows)
            yield [prof,'行切片' if name=='slices' else '内层 Map',value(name),value('used_'+name),value('unused_'+name)]
    table(['配方','计数对象','回收','再用','当次未用'],harvest())
    text('这是额外插桩的 6,400 次复用解码，原方案 → 新方案，不计入吞吐。回收数排除外层 Map。插桩的种子与原始筛选一致。另见[回收明细](raw/controls/guard-account/summary.csv)、[逐个种子与顺序检查](raw/confirm/stability.csv)、[输入顺序核对](raw/confirm/go126/order.log)和[版本校验](raw/guard-verify.log)。')
    links('confirm/go126','confirm/go127','confirm/ordinary')
    text('### 两处改动分别产生了什么影响')
    text('在原方案和新方案之间交换 dec_runtime.go，得到四种组合。A 在输入大幅变小时跳过回收，B 对无法借到的叶子行直接构造新对象。两个改动互相作用，表中列出同一轮中开关另一个改动时的两种直接对比。GroupsWide 没有指针结构体行，是 B 的空白对照。')
    def ablation():
        path='controls/guardparts'
        for prof in json.loads((raw/path/'plan.json').read_text())['profiles'].split(','):
            for op in ('Reuse','ReuseEdit'):
                pairs=[(original,'shrinkOnly'),('missOnly',new),(original,'missOnly'),('shrinkOnly',new),(original,new)]
                yield [prof+' '+opname[op]]+[fmt(path,prof,op,pair,i==4) for i,pair in enumerate(pairs)]
    table(['配方和操作','只加 A','已有 B 再加 A','只加 B','已有 A 再加 B','两者同时加入'],ablation())
    text('四个新种子，每个种子 6 轮，计时系数 6。每个操作共 24 个窗口，覆盖四种实现的全部 24 种先后次序。另见[所有配对](raw/controls/guardparts/gains.csv)与[按两个使用条件取几何平均的主效应](raw/controls/guardparts/effects.csv)。')
    text('### 行数相同，收到的字节数不同')
    text('每批 1,600 条。Even 组保持行数不变，Extra 在每类额外嵌套消息中隔一条追加一个未知的 16 KiB STRING 字段。每次增加 16,391 字节，已知字段逐字节相同，读取后重新编码的目标值不变。单一消息族改 800 条，Plus20 改 160 条。其余四组沿用变化的行数，均无需追加字段。')
    text('探测版在 ea0bc37 上检查首字段的容器头，能读到 2 至 256 行时用它限制访问旧行的数量。否则沿用输入大小提示。所有协议校验仍由正式解码器执行。该实验没有合入候选提交。')
    def preview():
        path='controls/signal'
        for prof in json.loads((raw/path/'plan.json').read_text())['profiles'].split(','):
            for op in ('Reuse','ReuseEdit'):
                pairs=[(first,original),(first,new),(first,'peekRows'),(new,'peekRows')]
                yield [prof+' '+opname[op]]+[fmt(path,prof,op,pair,i>0) for i,pair in enumerate(pairs)]
    table(['配方和操作','原方案 / PR #8','ea0bc37 / PR #8','探测版 / PR #8','探测版 / ea0bc37'],preview())
    text('四个独立种子，各 6 轮。系数 4，短于主复核。额外输入参与校验，未知字段被跳过，因此这里只比较同一行的每秒请求数，不跨配方比较字节带宽。[输入核对](raw/controls/signal/padding.log) · [全部配对](raw/controls/signal/gains.csv)')
    text('### 输入不变，只移动一个未知字段')
    text('这一轮保留了隔条出现的 16 KiB STRING，再给每条额外嵌套消息加一个未知 I32。Tail 放在最后，Front 放在最前。两组的每条消息拥有相同字段、字节数、已知值和相邻输入大小变化。下表的分母均为 ea0bc37。')
    text('探测版会推测首字段，按字节限制的版本根据本次输入设置访问上限。按行数限制的版本在本次解码读到合法的容器头后才回收旧行，限制可回收的旧行数，同时执行别名检查和淘汰。它只处理单字段、没有默认初始化方法的合格结构体。所有步骤都发生在 DecodeObject 返回之前。')
    def demand():
        path='controls/demand'
        for prof in json.loads((raw/path/'plan.json').read_text())['profiles'].split(','):
            for op in ('Reuse','ReuseEdit'):
                pairs=[(new,k) for k in ('peekRows','scaledRows','countRows')]
                yield [prof+' '+opname[op]]+[fmt(path,prof,op,pair,True) for pair in pairs]
    table(['配方和操作','探测首字段 / ea0bc37','按本次字节 / ea0bc37','按已校验行数 / ea0bc37'],demand())
    text('四个新种子，各 6 轮，系数 4。Long 不含可用这一行数策略的消息，可用于观察额外分支的影响。三个实验均在独立源码目录运行。按行数回收的库文件与 f85b805 一致。[顺序核对](raw/controls/demand/order.log) · [专项测试](raw/controls/demand/checkptr.log) · [全部配对](raw/controls/demand/gains.csv)')
    text('### 哪些情况下包长完全不能代表工作量')
    text('每批 320 条，四个新种子，每个种子 6 轮。Block64 将 Wide 的每条输入用一个未知字段补到恰好 65,536 B，原消息逐字节不变。Text 与 Even 都是 32 行，隔条把 128 个已知字符串从 12 B 延长至 192 B。Thin 在 32 行里保留 64 张空表。补齐和改变字符串长度都会改变工作集，下面只比较同一配方。')
    def constant_size():
        path='controls/challenge'
        for prof in json.loads((raw/path/'plan.json').read_text())['profiles'].split(','):
            for op in ('Reuse','ReuseEdit'):
                yield [prof+' '+opname[op]]+[fmt(path,prof,op,(first,k),True) for k in (new,'scaledRows','countRows')]
    table(['配方和操作','ea0bc37 / PR #8','按本次字节 / PR #8','已校验行数 / PR #8'],constant_size())
    text('核对[逐批摘要](raw/controls/challenge/volume.log)和[配对结果](raw/controls/challenge/gains.csv)。[单独插桩](raw/controls/demand-account/summary.csv)统计回收到的 Map 和切片有多少真正被借出。每次计数在实际入库时递增，能覆盖在读到容器头后才开始回收的策略。插桩程序不参与吞吐测试。')
    def recoveries():
        for prof in (f+t for f in ('Groups','Ten') for t in ('Even','Front','Varied','Wide','Skew')):
            row=[prof]
            for v in ('revised','scaledRows','countRows'):
                r=get('controls/demand-account','summary',version=v,profile=prof,op='Reuse',transition='total')
                need(r['calls']==6400,prof)
                row.extend([f"{r['used_maps']:,.0f}",f"{r['unused_maps']:,.0f}"])
            yield row
    table(['6,400 次复用解码','包长变化，用上','未用','本次字节，用上','未用','本次行数，用上','未用'],recoveries())
    text('这一表只数内层 Map。固定行数时，大的未知字段会让包长变化版错过本来能用的表。宽度变化时，回收得更多也可能增加白做的清理。旧对象的地址和 Map 遍历顺序会影响具体数量。')
    text('### 相同字节，接收方理解的字段不同')
    text('在额外嵌套消息上加入同一段元数据。Solo 只认识容器。Scalar 还认识必填序号和标签，Init 识别相同字段并调用 InitDefault，Rpc 还会解出字段 255 的 Base 和其中的一张表。每个配方、种子在四种接收端都有完全相同的输入字节和次序。单条写回比 Solo 多 0、28、28、125 B，不能跨行比较绝对读改写耗时。')
    text('每组 800 条。四个新种子，各 6 轮。最后一种候选仅作实验，相对 f85b805 放宽了同一个根结构里普通标量字段的限制。有初始化方法或第二个容器时仍执行原来的回收路径。下表只比较同一行中不同版本的吞吐。')
    def views():
        import schema_effect
        key='controls/schema'
        for prof in schema_effect.shapes:
            for op in ('Reuse','ReuseEdit'):
                yield [prof+' '+opname[op]]+[fmt(key,prof,op,pair,True) for pair in
                    ((first,new),(first,'countRows'),(first,'scalarRows'),('countRows','scalarRows'))]
    table(['配方和操作','按包长 ÷ PR #8','按行数 ÷ PR #8','允许标量 ÷ PR #8','允许标量 ÷ 按行数'],views())
    text('另用 checkptr 逐项核对同一消息的四种接收类型、缺失必填字段、缺省标签、缺少 STOP 和相邻消息。见 [输入摘要与写回字节](raw/controls/schema/matches.csv)、[专项测试](raw/controls/schema/scalarRows-schemas.log)和[原始配对](raw/controls/schema/gains.csv)。')
    text('### 在默认初始化前估计需要多少旧行')
    text('另外四个种子，同样的 6 组输入和 4 种目标。从 ea0bc37 出发，最多查看 12 个字段头，按类型和字段号定位第一个可回收容器。仅对 2 至 256 行的特定布局限制回收次数。遇到其他容器、超限或无法识别就沿用包长判断。新的尝试不留待处理的旧指针，解码器照常从头验证、分配、初始化和填充。')
    def preview():
        import schema_effect
        key='controls/roothint'
        for prof in schema_effect.shapes:
            for op in ('Reuse','ReuseEdit'):
                yield [prof+' '+opname[op]]+[fmt(key,prof,op,pair,True) for pair in
                    ((first,new),(first,'countRows'),(first,'rootHint'),(new,'rootHint'),('countRows','rootHint'))]
    table(['配方和操作','包长 ÷ PR #8','已读行数 ÷ PR #8','提示 ÷ PR #8','提示 ÷ 包长','提示 ÷ 已读行数'],preview())
    text('逐批核对[输入](raw/controls/roothint/matches.csv)和[吞吐量](raw/controls/roothint/gains.csv)。另做[提示边界与回收检查](raw/controls/roothint/checkptr.log)、[默认值和相邻输入](raw/controls/roothint/rootHint-schemas.log)以及连续解码和错误位置差分。')
    text('### 无须为业务类型生成文件，按容器统一选择子项编码方式')
    text('都在 PR #8 上做相同的量长和写入。先把固定大小或只有一个变长区的子项量长规则移到 Map 循环外。其余两版在同一量长规则上继续改变 i32 键的列表写入。一个仍逐项调用原生叶子程序，另一个尝试直接在 Go 循环中连续写出两项 8 字节标量之间夹一个字符串的结构。字段号和偏移量来自当前类型，空指针保持 STOP 语义。')
    def flat_rows():
        import flat_write
        path='controls/flat'
        for name in flat_write.profiles:
            for op in flat_write.operations:
                pairs=[('release8',v) for v in flat_write.versions[1:]]+[('flatSize','flatLoop')]
                yield [name+' '+opname[op]]+[fmt(path,name,op,pair,True) for pair in pairs]
    table(['配方和操作','只改量长','量长和叶子程序','量长和 Go 循环','Go 循环 ÷ 只改量长'],flat_rows())
    text('每批 1,600 条，4 个新种子，每种子 6 轮。另测单键表，在相同消息上的完整输出、短缓冲的错误与已写字节、直接写入和前缀追加都参与检查。另一个单独构建按消息计数，核对量长与写入实际命中率。[计数](raw/controls/flat/coverage.log) · [专项测试](raw/controls/flat/flatLoop-edge.log) · [配对结果](raw/controls/flat/gains.csv)')
    text('### 用普通 Go 在编译期展开字段访问')
    text('对合格结构体从 Tero 自己解析的类型信息生成按字段写入的 Go 函数。通过测试构建内部的函数入口执行，调用方继续调用原接口。其余类型走原来的编解码器。三个版本分别使用普通 Go 循环、加入原有的双键预测，或只生成带双键预测的量长代码。分母均为相同写法的 ea0bc37。')
    def generated():
        import static_write
        covered=static_write.verify(raw/'controls/static')
        for prof,n in covered.items():
            for op in ('Encode','EditWrite','ReuseEdit'):
                yield [prof+' '+opname[op],f'{n}/1600']+[fmt(path,prof,op,(new,variant),variant=='staticPairs')
                      for path in ('controls/static','controls/staticappend') for variant in ('staticRange','staticPairs','staticSize')]
    table(['配方和操作','覆盖条数','量长写入 · 普通','量长写入 · 预测','只生成量长','追加 · 普通','追加 · 预测','追加 · 只生成量长'],generated())
    text('两次独立实验共用 4 个新种子，每个种子六轮。只比较同一写法内的版本。生成器不会学习消息内容或保留上一次调用的长度。这里只试验写入端，解码仍为原实现。附加验证包括字段变化、短缓冲边界、追加保留前缀与按相同规则重排 Map 后的字节核对。原型未进入提交。[类型清单](raw/controls/static/schema.json) · [专项](raw/controls/static/staticPairs-wires.log) · [量长写入](raw/controls/static/gains.csv) · [追加](raw/controls/staticappend/gains.csv)')
    text('### 常见结构体列表，整行处理能否省掉多次分派')
    text('这里从 ea0bc37 出发。按字段类型生成读取步骤，对同时含有字符串列表和字符串表的扁平结构体，先在有限范围内核对字段、长度和 STOP。全部命中后再构造独立值，未命中从原位置继续。第一版只在复用目标的子对象中应用，第二版也在普通解码的连续数组上应用，第三版把字符串载荷逐段复制改为复制完整行后切分，可能增加分配字节。三种都在本次解码内完成。未修改默认库。')
    def items():
        path='controls/items'
        for prof in json.loads((raw/path/'plan.json').read_text())['profiles'].split(','):
            for op in ('Decode','Reuse','ReuseEdit'):
                modes=('itemReuse','itemPack','itemSpan')
                yield [prof+' '+opname[op]]+[fmt(path,prof,op,(new,v),True) for v in modes]+[
                    ' → '.join(f"{info(path,prof,v,op)['B']:,.0f}" for v in (new,'itemPack','itemSpan'))]
    table(['配方和操作','仅复用','只复制载荷','复制整行','B/条，基线 → 载荷 → 整行'],items())
    text('四个额外种子，各 6 轮，系数 5。GroupsWide 不含这种结构体，作为空白对照。异常输入检查在 checkptr=2 下比对已消费的长度、错误类型、错误文本与结果的 JSON 摘要。覆盖空串、负数、重复键、缺失与未知字段、非零默认值和已完成的前缀。见 [边界记录](raw/controls/items/itemPack-edges.log) 和 [完整配对](raw/controls/items/gains.csv)。')
    text('### 能否共用一份列表写入逻辑')
    text('对于有一个变长字段的叶子程序，提取结构体列表的量长和写入循环。调用定制写入器时仍保留原编码器的行为。写入不下的元素连同其后的元素，全部回到原路径。首轮的 flatCalls 只改 i32 键下的列表写入，另外两版把相同的逻辑用于 i32、i64、枚举或字符串键。全部以 PR #8 为分母，基线和 flatCalls 与上轮使用相同的源码。')
    def payload_effects():
        import row_payload
        exp='controls/payload'
        for k in row_payload.profiles:
            for op in row_payload.operations:
                yield [k+' '+opname[op]]+[fmt(exp,k,op,('release8',v),True) for v in row_payload.versions[1:]]
    table(['配方与操作','只改 i32 写入','复用既有写入函数','循环内直接进叶子程序'],payload_effects())
    text('四个独立种子，每种子六轮。额外覆盖二进制值、空列表、nil 元素、枚举、调用重入和每个截断位置的已写前缀，大于 256 B 的消息抽查头尾的截断。直接使用 Thrift 字节构造预期完整输出。[专项检查](raw/controls/payload/sharedRows-edges.log) · [配对结果](raw/controls/payload/gains.csv)')
    text('### 固定消息集合与列表位置，改变长短切换频率')
    text('同一个 ea0bc37 程序，只为结构体列表增加一个备用目标，读取列表头的成本算进计时。用 8 个新种子，每个种子先对六次配对取中位数，再在八个种子间取中位数。表中胜出次数按种子计算。切换数包含批尾到下一批批首。Cycle 后的数字为一轮中连续长列表的最大数量，短列表按相同的轮数均分。')
    def order_effects():
        import list_order
        section='controls/listorder'
        for k in list_order.profiles:
            dec,edit=[get(section,'seed-summary',profile=k,op=o) for o in ('Reuse','ReuseEdit')]
            def combined(r):
                return f"{r['wall']:.3f}×（{int(r['faster'])}/8）"
            yield [k,f"{dec['switches']:,.0f}",f"{dec['fraction']:.1%}",combined(dec),combined(edit),
                   f"{dec['base_B']:,.0f} → {dec['candidate_B']:,.0f}"]
    table(['输入','每批切换数','切换率','复用解码','复用读改写','解码分配 B/条'],order_effects())
    text('每个种子核对短列表和长列表各自的完整字节序列，其他帧的位置和内容，以及目标选择与实际行数是否相符。变化只发生在列表所在的槽位。该顺序是测试构造，不在计时中对线上请求排队或重排。[输入证明](raw/controls/listorder/order.log) · [按种子比较](raw/controls/listorder/seed-summary.csv)')
    text('### 被去重表拒绝的旧元素为什么会留下大字符串')
    text('解码器把 1,600 个元素放在同一连续数组。调用方将最后一个标题改成独立的 2 MiB 字符串。随后连续解码只含两个元素的小消息，每次仍借用该数组里的两个对象。对照组只把标题留空。每组对比三次，交替先后顺序。保留解码器与输出，强制两次 GC。下表为有标题与空标题的存活堆差额中位数，单位 KiB。检查旧标题是否仍在用的步骤早于 GC，读取存活堆时已经离开持有旧元素的函数。')
    def live_results():
        section='controls/cleanup'
        for v in ('release8','safe8','safeClean','revised','guardClean','countRows','countClean'):
            snapshots=[get(section,'heap',version=v,small_calls=n) for n in (1,68)]
            yield [v]+[f"{float(item['median_delta'])/1024:,.1f}" for item in snapshots]+[f"{snapshots[-1]['reference_bytes']:,.0f}"]
    table(['构建','1 条后 KiB','68 条后 KiB','最后旧标题字节数'],live_results())
    def listperf():
        from list_cleanup import profiles
        exp='controls/cleanup'
        for k in profiles:
            yield [k]+[fmt(exp,k,op,pair,True) for pair in [('safe8','safeClean'),('revised','guardClean')] for op in ('Reuse','ReuseEdit')]
    table(['配方','第一步解码','第一步读改写','按包长版解码','按包长版读改写'],listperf())
    text('上表每一列都单独比较同一版本应用 [list-cleanup.patch](list-cleanup.patch) 前后的吞吐。测试只改动复用解码。三种已叠加修复的版本还分别核对根模块、tests 模块、逐字节截断和旧对象所有权。按行数版没有单独测此补丁的吞吐。[存活堆](raw/controls/cleanup/heap.csv) · [实测吞吐](raw/controls/cleanup/gains.csv) · [第一步的原始记录](raw/controls/cleanup/safeClean-heap.log)')
    text('### 单目标在长列表后收到短列表时需要回收多少内层对象')
    text('保持一个目标和原有接口。第一项实验清空同一旧数组中因去重冲突或容量上限未被收入复用池的结构体，避免仍在使用的元素保留相邻元素上的旧字符串和表。后两项还在第一字段为可识别的指针结构体列表且上次更长时，只访问前 N 个非空旧子对象的内部容器，或借到足够的表和切片再停止。N 为传入的列表元素数。')
    def itemlimits():
        path='controls/itemcap'
        for prof in json.loads((raw/path/'plan.json').read_text())['profiles'].split(','):
            for op in ('Reuse','ReuseEdit'):
                methods=('zeroChildren','exactChildren','enoughChildren')
                yield [prof+' '+opname[op]]+[fmt(path,prof,op,(new,v),True) for v in methods]+[
                    ' / '.join(f"{info(path,prof,v,op)['B']:,.0f}" for v in (new,*methods))]
    table(['配方和操作','仅补清空','前 N 行','足够后停止','分配 B/条，基线与三种方法'],itemlimits())
    text('基线为 ea0bc37。4 个新种子，每种子 6 轮。前缀不符合预期时仍补清空，但不缩减回收数量。完整解码和写回均保留。边界测试先读 24 行，再解码包含截断和错误的 4 行输入。[同数组残留，PR #8](raw/controls/itemcap/release8-collision.log) · [补清空后](raw/controls/itemcap/zeroChildren-collision.log) · [差分](raw/controls/itemcap/enoughChildren-edges.log) · [全表](raw/controls/itemcap/gains.csv)')
    text('### 把单行中的字段循环展开')
    text('测试编译器按字段类型顺序预先展开读取逻辑，保留实际字段 ID、内存偏移与可选性检查。仅覆盖一类含可选字符串、数字指针、字符串列表和字符串表的结构，其余走原路径。相同 IDL 用不同偏移、不同 ID 的测试结构核对。三列均相对 ea0bc37，最后一列在相同复制策略下直接比较解释循环与展开循环。')
    def unrolled():
        path='controls/linear'
        for prof in json.loads((raw/path/'plan.json').read_text())['profiles'].split(','):
            for op in ('Decode','Reuse','ReuseEdit'):
                pairs=[(new,'itemSpan'),(new,'linearSpan'),(new,'linearPack'),('itemSpan','linearSpan')]
                yield [prof+' '+opname[op]]+[fmt(path,prof,op,p,True) for p in pairs]
    table(['配方和操作','字段循环，整行','展开，整行','展开，只复制载荷','同为整行，展开 ÷ 字段循环'],unrolled())
    text('每组四个新种子，逐批六轮。组内核对输入和实际处理量。另用 checkptr=2 核对未知字段、缺失字段、重复键、截断、默认值和已完成的部分结果。[专项](raw/controls/linear/linearSpan-check.log) · [差分](raw/controls/linear/linearPack-edges.log) · [全表](raw/controls/linear/gains.csv)')
    text('## 1. 固定调用方式，延长计时')
    text('每个配方每批 1,000 条。6 个种子，各 4 轮。计时系数 12。编码包含 EncodedSize 和 EncodeObject，写入足够大的连续缓冲。普通解码每次创建新结果。复用解码为每种类型保留解码器和目标。两种读改写均执行预定的字段操作并重新编码。')
    table(['配方']+[opname[k] for k in ops],([f]+[fmt('sustained',f,o) for o in ops] for f in families))
    table(['配方和操作','配对倍率与区间','条/秒','分配 B/条','分配次数/条'],
          ([f+' '+opname[o]]+measured('sustained',f,o) for f in families for o in ('Decode','Reuse','ReuseEdit')))
    text('Groups 是 i32 键对应字符串表列表，Ten 是十层列表，OneI32 是 i32 键对应短结构体指针列表。Fleet 每批按 600、300、100 条混合网关、列表和批处理样本。Plus5 与 Plus20 依次将 5% 和 20% 留给额外嵌套，其内部按 OneI32、Groups、Ten 分配 60%、20%、20%。基础三类本身也包含容器。具体配方见 [binding.json](bench/binding.json)。')
    links('sustained','accept')
    text('## 2. 换一组种子，同时控制窗口和先后顺序')
    text('每个种子、每个操作，两个版本各自使用一个常驻进程。短窗口与 48 倍长窗口交错执行。窗口长度与版本先后四种组合各出现一次。下表各行有 24 组四次计时。最后两列是每个窗口自动 GC 次数的中位数。')
    for version,name in (('1.26.12','horizon'),('1.27.5','horizon127')):
        text(f"### Go {version}")
        table(['配方与操作','短窗口','长窗口与区间','长窗口各输入种子的中位数范围','长短倍率之比与区间','短 GC','长 GC'],
              ([r['profile']+' '+opname[r['op']],f"{r['brief_gain']:.3f}×",
                f"{r['long_gain']:.3f}× [{r['long_low']:.3f}, {r['long_high']:.3f}]",
                f"{r['long_seed_min']:.3f}–{r['long_seed_max']:.3f}",
                f"{r['long_over_brief']:.3f} [{r['low']:.3f}, {r['high']:.3f}]",
                f"{r['brief_base_gc']:g} → {r['brief_candidate_gc']:g}",f"{r['long_base_gc']:g} → {r['long_candidate_gc']:g}"]
               for r in records(name,'summary')))
        text(f"[每个窗口的顺序、GC 与倍率汇总](raw/{name}/summary.csv) · [短窗口原始统计](raw/{name}/brief/gains.csv) · [长窗口原始统计](raw/{name}/long/gains.csv)")
    text('长短倍率之比逐组计算。小于 1 表示长窗口测到的速度提升更小。GC、处理器频率和调度都可能变化。不能据此将所有差异归因于 GC。两个 Go 版本使用相同输入，分别完成实验。跨版本的绝对计时还受执行时段影响。[各实验按种子、先后和 GC 分解](raw/stability.csv)')
    text('## 3. 哪些结果能复用')
    text('这里保持同一组输入摘要和请求顺序，双方均按表内策略逐条选择已有接口。R 后的数字为随机复用百分比。OnlyNested 只复用三种额外嵌套，OnlyGroups 只复用 Groups 和 Ten，EscapeNested 让三种额外嵌套都使用独立结果。6 个种子各 4 轮，计时系数 16。')
    def ownership():
        for r in records('steady','ownership'):
            if r['op']!='Reuse':continue
            name=r['profile']
            yield [name,f"{r['reuse_pct']:.1f}%",f"{r['reuse_input_pct']:.2f}%",
                   fmt('steady',name,ci=True),fmt('steady',name,'ReuseEdit',ci=True)]
    table(['策略','复用条数占比','复用字节占比','解码','读改写'],ownership())
    text('同一消息的结果若需要跨越解码器的下一次使用，不能简单套用全复用结果。策略还决定临时对象的分配量、生命周期和 GC 频率。不要用全复用收益乘以可复用的请求比例估计总收益。')
    links('steady','mixed')
    text('### 区分解码器复用和目标复用')
    text('所有行都使用现有的 ReusableDecoder。原设定按类型保留解码器与目标。第一组改变目标寿命，第二组改变解码器数量。每组单独测量原设定。每个提交只编译一次，三种运行方式均指向同一可执行文件。四个种子各六轮，四份进程的全部 24 种先后顺序各出现一次。')
    for study,title in (('destination','保留解码器，每条新建一个目标'),('decoder','保留每种类型的目标，一个工作协程只用一个解码器')):
        text(f'**{title}**')
        table(['配方和操作','原设定候选 / PR #8','改后候选 / PR #8','改后倍率区间','仅切换候选的用法','候选分配次数','改后零 GC 窗口'],
              ([r['profile']+' '+opname[r['op']],f"{r['type_gain']:.3f}×",f"{r['alternate_gain']:.3f}×",
                f"[{r['alternate_low']:.3f}, {r['alternate_high']:.3f}]",f"{r['full_change_gain']:.3f}×",
                f"{r['full_allocs']:.2f} → {r['alt_full_allocs']:.2f}",f"{r['alt_base_no_gc']:g} → {r['alt_full_no_gc']:g}"]
               for r in records('controls/lifetime','summary') if r['study']==study))
    text('切换列保持候选实现相同，直接计算改后吞吐与原设定之比。零 GC 列为改后 PR #8 和候选各 24 个窗口中没有触发自动回收的个数。轮换多种目标时，每次使用完结果才继续下一次解码。即使每次传入新目标，解码器拥有的字符串和字节也有使用期限。')
    text('[完整表](raw/controls/lifetime/summary.csv) · [二进制与源码摘要](raw/controls/lifetime/builds.json) · [新建目标](raw/controls/lifetime/destination/gains.csv) · [每协程一个解码器](raw/controls/lifetime/decoder/gains.csv)')
    text('## 4. 改大工作集，改变形状和配比')
    text('每批 16,000 条与每批 1,000 条使用同一组 4 个种子，每种 6 轮。每批独立生成并配平，单条消息不逐条对应。Changed 同时改变字段演进、次序、键规律和键数。')
    table(['配方','1,000 条复用','16,000 条复用','1,000 条复用读改写','16,000 条复用读改写'],
          ([k]+[fmt(s,k,o,ci=True) for o in ('Reuse','ReuseEdit') for s in ('stress','larger')]
           for k in ('Fleet','Plus20','Plus20Changed')))
    table(['服务或变化','编码','普通解码','复用解码','复用读改写'],
          ([k]+[fmt('stress',k,o) for o in ('Encode','Decode','Reuse','ReuseEdit')]
           for k in ('Gateway','Feed','Batch','Fleet','Burst','Evolved','Plus20','Plus20Burst','Plus20Evolved','VariedPlus20','Plus20Changed')))
    text('等字节组每批 1,600 条。4 个种子各 6 轮。同一配方下四档的每种服务和消息类型的输入总量逐种子相同。Even 均匀，Varied 改变行长，Wide 引入特别宽的行，Skew 还使部分内层表跨过 64 项门槛。OneI32 没有内层表，后两档等价。编辑后写回的字节数可不同。')
    def geometry():
        for f in ('Plus5','Plus20','Groups','Ten','OneI32'):
            for mode in ('Even','Varied','Wide','Skew'):
                k=f+mode
                s=get('geometry','profiles',profile=k)
                yield [k,f"{s['mean_B']:,.1f}",f"{s['p50_B']:,.0f}",f"{s['p99_B']:,.0f}",
                       fmt('geometry',k,ci=True),fmt('geometry',k,'ReuseEdit',ci=True)]
    table(['等字节配方','均值 B','P50 B','P99 B','复用解码','复用读改写'],geometry())
    links('stress','larger','geometry')
    text('### 行数波动时，多少旧存储没有再次用上？')
    text('同一批输入在插入计数器的独立进程内执行两遍，仅统计第二遍。使用上次目标里可安全回收的表、切片和子对象，未被本次解码取走的条目在返回前释放引用。表只统计内层字符串 Map，切片包含外围的列表。计数不参与吞吐。每档 6,400 条。')
    def recovered():
        for k in ('GroupsEven','GroupsVaried','GroupsWide','GroupsSkew','TenEven','TenVaried','TenWide','TenSkew','OneI32Even','OneI32Varied','OneI32Wide'):
            def consumed(tag,what):
                r=get('controls/account','summary',version=tag,profile=k,transition='total',op='Reuse')
                pct=r['used_'+what+'_pct']
                return '—' if pct is None else f"{r['used_'+what]:,.0f} / {r[what]:,.0f} ({pct:.1f}%)"
            yield [k]+[consumed(tag,what) for what in ('maps','slices') for tag in ('geometryAccepted','admit')]
    table(['分布','原候选用掉的表 / 收集的表','限制后','原候选用掉的切片 / 收集的切片','限制后'],recovered())
    text('原表中的 drop4 表示上一条的外层行数至少为本条的四倍，rise4 为反向变化。[按前后两条的行数变化分解](raw/controls/account/summary.csv) · [计数测试](extra/row_account_test.go)')
    text('### 能不能提前跳过用不完的回收？')
    text('分两批筛选，用不同种子。每批四个版本、24 组，按 24 种顺序配平。每个倍率均以当批 PR #8 为基线。实验策略同时给短结构体行增加一条未匹配时的直接新建路径。计时包含全部工作，不能把全部速度差异归因于回收本身。')
    text('第一批用当前输入每 32 字节给一个位置，另留 8 个。admit 遇到超出这一估计的旧行集合时跳过其回收。proportional 只回收到预算用完。预算只影响复用决策，不影响协议校验和返回内容。')
    text('第二批使用与前一批不同的种子。ratio 在同一目标的上次输入长度超过本次两倍时跳过行回收，长度记到 65,535 字节。fit 在 ratio 基础上，从最近八个短结构体行里优先选择容量最接近的可用行。')
    for study,kinds in [('screen',['geometryAccepted','admit','proportional']),('decision',['admit','ratio','fit'])]:
        path='controls/'+study
        names=json.loads((raw/path/'plan.json').read_text())['profiles'].split(',')
        table(['分布']+[k+' 解码' for k in kinds]+[k+' 读改写' for k in kinds],
              ([name]+[fmt(path,name,op,('geometry8',tag)) for op in ('Reuse','ReuseEdit') for tag in kinds] for name in names))
        links(path)
    text('### 用当前消息长度选择可复用目标')
    text('固定每个工作协程、每种 Go 类型持有一个 ReusableDecoder。单目标对照保持原写法。另一种写法按 1、2、4、8、16 KiB 分成六档，按需创建目的对象。每次选择和完整解码均在计时内。上一条消息在下一次调用前已消费，所有权限制不变。两种写法使用同一份二进制。')
    def bands():
        group='controls/slots'
        for name in json.loads((raw/group/'plan.json').read_text())['profiles'].split(','):
            a,b=[get(group,'heap',profile=name,version=v) for v in ('singleFull','bandsFull')]
            yield [name,fmt(group,name,'Reuse',('single8','singleFull')),fmt(group,name,'Reuse',('bands8','bandsFull')),
                   fmt(group,name,'Reuse',('singleFull','bandsFull'),True),fmt(group,name,'ReuseEdit',('singleFull','bandsFull'),True),
                   f"{a['targets']:g} → {b['targets']:g}",f"{a['bytes_per_worker']/1024:.1f} → {b['bytes_per_worker']/1024:.1f}"]
    table(['分布','单目标候选 / PR #8','分档候选 / PR #8','仅候选改分档，解码','仅候选改分档，读改写','候选目标数','候选保留 KiB / 协程'],bands())
    text('保留量为独立测试的活动堆差值。每次预热后增加 12 套只保留解码器与目的对象的状态，再强制回收，按 12 套平均，汇总三个种子的中位数。结果依赖每档最后出现的消息。未将不再引用的输入索引和输出缓冲计入目标。该用法需要调用方管理多个可复用目标，不能计入库内默认收益。')
    text('[目标分档吞吐](raw/controls/slots/gains.csv) · [保留内存](raw/controls/slots/heap.csv) · [选择与验证代码](extra/target_bands_test.go)')
    text('### 单独处理长短列表需要多大代价')
    text('ListOfPtrStructs_8 和 ListOfPtrStructs_64 的 Go 类型相同。复用时先用一个目标处理两种长度，再测试四种分配方式。所有模式运行同一份 ea0bc37 二进制，保持每个工作协程、每个类型一台解码器。对比每类型一个目标、只给该列表类型两个目标、所有类型最多两个、所有类型最多六个。两个目标的分界是 4 KiB。选择目标的时间也计入完整操作。')
    def focused():
        exp='controls/listbands'
        for name in json.loads((raw/exp/'plan.json').read_text())['profiles'].split(','):
            modes=['oneTarget','twoLists','twoEach','sixEach']
            side=[get(exp,'heap',profile=name,mode=v) for v in modes]
            x=side[0]
            yield [name,f"{x['switches']:g} / {x['short']+x['long']:g}",f"{x['over']+x['under']:g}"]+[
                fmt(exp,name,'Reuse',(modes[0],v),i==0) for i,v in enumerate(modes[1:])]+[
                fmt(exp,name,'ReuseEdit',(modes[0],modes[1]),True),
                ' / '.join(f"{r['live_B']/1024:.1f}" for r in side)]
    table(['配方','长短切换 / 列表','跨阈值例外','只分列表','两档','六档','只分列表读改写','保留 KiB，依次为四种方式'],focused())
    text('独立测量三个种子，按循环顺序统计两类列表切换次数。短列表包含 6 至 10 项，长列表包含 48 至 80 项。跨阈值例外包括短列表达到 4 KiB 或长列表低于 4 KiB 的消息。Long 只含长列表。请按实测数据判断分界，不应照搬到其他服务。详见[堆与分界](raw/controls/listbands/heap.csv)和[同一实现的四种调用方式](raw/controls/listbands/gains.csv)。')
    text('### 当包长刚好能分开长短列表时，会高估多少收益')
    text('以下每条都调用完整解码器，对同一种结构体列表最多保留两个目标。按包长以 4 KiB 为界，后两种方式以 32 项为界。首字段方案只认起始位置的已知列表。查找计数的方案最多检查 12 个字段头或结束符，支持跳过定长数字、字符串和简单结构，遇到不支持的情况就用第一个目标。提示只用于选择目标，真正的返回位置、解码结果与错误由原解码器决定。')
    def hint_effects():
        path='controls/route'
        methods=['oneList','bytesList','prefixList','countList']
        for profile in json.loads((raw/path/'plan.json').read_text())['profiles'].split(','):
            logs=[get(path,'heap',profile=profile,version=v) for v in methods]
            yield [profile]+[fmt(path,profile,'Reuse',(methods[0],v),v=='countList') for v in methods[1:]]+[
                fmt(path,profile,'ReuseEdit',(methods[0],methods[3]),True),
                ' / '.join(str(int(x['mismatches'])) for x in logs[1:]),
                ' → '.join(f"{x['live_B']/1024:.1f}" for x in (logs[0],logs[3]))]
    table(['配方','按包长','只看首字段','查找计数','查找计数读改写','三种分组与实际长短不符次数','保留 KiB，单目标 → 查找计数'],hint_effects())
    text('本组用同一份 ea0bc37 可执行文件。Pad 和 Front 分别在末尾和开头追加同一个未知 STRING，将短列表和长列表都填至 16,384 B，其他消息保持原样。Last 将所有消息演进一次，再对列表消息填充。前 3 个种子分别统计与实际长短不符的次数并测保留量，计时使用全部 4 个种子。长短分组不符也必须完整读出正确内容。见[计数和内存](raw/controls/route/heap.csv)与[二进制摘要](raw/controls/route/binaries.json)。')
    def join_routes():
        path='controls/routejoin'
        for profile in json.loads((raw/path/'plan.json').read_text())['profiles'].split(','):
            for op in ('Reuse','ReuseEdit'):
                pairs=[('oneList8','countList8'),('oneList','countList'),('oneList8','oneList'),
                       ('countList8','countList'),('oneList8','countList')]
                yield [profile+' '+opname[op]]+[fmt(path,profile,op,p,True) for p in pairs]
    table(['配方和操作','只改调用，PR #8','只改调用，ea0bc37','只改实现，单目标','只改实现，双目标','同时改变实现和调用'],join_routes())
    text('第二组 4 个新种子。前两列只改变调用方式，第三和第四列只改变库版本。最后一列将 PR #8 单目标与 ea0bc37 双目标同轮配对，两项收益不应分开归因。计时均包含选择目标、完整解码和相应的写回。共用解码器时，上一次结果中的字符串和二进制仍有原来的有效期。')
    links('controls/route','controls/routejoin')
    text('### 行与小表留在同一位置有什么用')
    text('对只有一个元素、且底层容量合适的行，尝试把清空的表留在原切片中，一起借出。另一种改动在满足条件时直接解析只有一张表的行。两种改动各自和组合都与 b74890f 的库代码比较，四个种子各 6 轮。')
    def attached_rows():
        for path in ('attached','attached-shape'):
            plan=json.loads((raw/path/'plan.json').read_text())
            left,*right=plan['versions'].split(',')
            for prof in plan['profiles'].split(','):
                for op in plan['ops']:
                    yield [prof+' '+opname[op]]+[fmt(path,prof,op,(left,k),True) for k in right]
    table(['配方和操作','行和表一起回收','直接解析单表行','同时启用'],attached_rows())
    text('单看一起回收，原配方的 Groups 和 Ten 复用解码都有收益。改用变长行后，GroupsVaried 和 TenVaried 的区间都跨过了 1。不能据此推广到更多行形状。这组改动只在实验包内。另见[活跃对象测量](raw/attached-heap/summary.csv)和[预留容量测量](raw/attached-hidden/summary.csv)。')
    links('attached','attached-shape')
    text('## 5. 编码方式和输出缓冲')
    text('### PR #8 上的单独对照')
    text('三种方式在同一批输入上交错计时。先量长再写入和原追加均直接使用 PR #8。第三种做法在 PR #8 上使用第一个直接容器的长度来选择容量提示，预计已有缓冲还不到所需容量的一半时，先量长再决定是否扩容。只保留数字，结果仍由完整编码器写出。全部使用同一版解码器。')
    text('每批 1,600 条输入，每个种子覆盖三种方式的六种运行顺序。表中对每批的中位数再等权取中位数，区间取 12 个新种子中第 3 和第 10 个值。三种容量下按种子核对相同的输入摘要。空缓冲和 1 KiB 留住最后八条输出，扩容不改变下次容量。足量缓冲只保留一个可直接重用的输出。请在相同缓冲条件下比较。')
    import capacity
    for mode,name in zip(capacity.modes,('空缓冲','1 KiB 轮换','足量缓冲')):
        key='controls/capacity-'+mode
        def capacity_rows():
            for k in capacity.profiles:
                for op in capacity.ops:
                    a,b,c=capacity.versions
                    def value(x,y):return get(key,'seed-summary',profile=k,op=op,base=x,candidate=y)
                    def result(r):return f"{r['wall']:.3f}× [{r['lo']:.3f}, {r['hi']:.3f}]"
                    direct,adjusted,both=value(a,b),value(b,c),value(a,c)
                    yield [k+' '+opname[op],result(direct),result(adjusted),result(both),
                           f"{adjusted['faster']:g}/12",
                           ' → '.join(f"{v:,.0f}" for v in [direct['base_B'],direct['candidate_B'],both['candidate_B']])]
        table([name,'原追加 ÷ 先量长','预测追加 ÷ 原追加','预测追加 ÷ 先量长','预测胜原追加','分配 B/条'],capacity_rows())
        text('分配量按先量长、原追加、预测追加排列。[按批统计](raw/'+key+'/seed-summary.csv) · [逐轮统计](raw/'+key+'/gains.csv) · [边界检查](raw/'+key+'/checkptr.log)')
    text('### 外面只有一项，里面有多少行')
    text('十层列表里的 TenWide、TenEven 都包着八层单元素列表。Ten 使用原来的四组结构。第二个原型从第一个列表向里读，最多 12 层，遇到多元素或空列表就停。所有列都用 PR #8 的 AppendObject 接口。每个种子汇总六种顺序，八个全新种子等权，区间取八个中位数的最小值和最大值。')
    import wrapper_width
    for mode,name in zip(wrapper_width.modes,('空缓冲','轮换 1 KiB','足量缓冲')):
        key='controls/deep-'+mode
        def wrapped():
            for k in wrapper_width.profiles:
                for op in wrapper_width.ops:
                    def v(a,b):return get(key,'seed-summary',profile=k,op=op,base=a,candidate=b)
                    def show(r):return f"{r['wall']:.3f}× [{r['lo']:.3f}, {r['hi']:.3f}]"
                    a,b,c=wrapper_width.versions
                    outer,inner,pair=v(a,b),v(a,c),v(b,c)
                    yield [k+' '+opname[op],show(outer),show(inner),show(pair),
                            ' → '.join(f"{x:,.0f}" for x in (outer['base_B'],outer['candidate_B'],inner['candidate_B']))]
        table([name,'外层 ÷ 原追加','分叉处 ÷ 原追加','分叉处 ÷ 外层','原追加 → 外层 → 分叉处，B/条'],wrapped())
        text('[独立批次](raw/'+key+'/seed-summary.csv) · [边界验证](raw/'+key+'/checkptr.log)')
    text('### 只处理没有缓冲的追加')
    text('用同一组 108 批输入复核 3 种实现。译码器均来自 PR #8。原型按首个分叉的行数选择容量，零容量版本 539c985 只在 cap(dst) 为零时选择容量。三种实现都用 AppendObject。每个种子先汇总六种顺序，区间取 12 个种子中位数的第 3 与第 10 位。')
    import cold_append
    for mode,name in zip(cold_append.modes,('空缓冲','轮换 1 KiB','足量缓冲')):
        key='controls/cold-'+mode
        def cold_rates():
            for k in cold_append.profiles:
                for op in cold_append.ops:
                    def v(a,b):return get(key,'seed-summary',profile=k,op=op,base=a,candidate=b)
                    def f(r):return f"{r['wall']:.3f}× [{r['lo']:.3f}, {r['hi']:.3f}]"
                    a,b,c=cold_append.versions
                    left,right,pair=v(a,b),v(a,c),v(b,c)
                    yield [k+' '+opname[op],f(left),f(right),f(pair),int(right['faster']),
                           ' → '.join(f"{x:,.0f}" for x in (left['base_B'],left['candidate_B'],right['candidate_B']))]
        table([name,'原型 ÷ 原追加','539c985 ÷ 原追加','539c985 ÷ 原型','539c985 快于原版的种子数','三者分配 B/条'],cold_rates())
        text('[按批统计](raw/'+key+'/seed-summary.csv) · [时序和分配](raw/'+key+'/by-seed.csv) · [边界验证](raw/'+key+'/checkptr.log)')
    text('### 同一批输入，重试率与输出容量')
    text('单独计数的程序会先预热一整批，再执行一整批。每项覆盖 12 × 1,600 次追加。每次重试都丢弃第一次写入的缓冲，重新量长和完整写入。最后三列只计算输出切片容量，按所有消息平摊。它与堆分配量不同，后者还包含对齐与其他调用产生的分配。')
    def attempts(folder):
        for k in cold_append.profiles:
            for op in cold_append.ops:
                for v in cold_append.versions:
                    a=get('controls/'+folder,'summary',profile=k,op=op,kind='Overall',version=v)
                    yield [k+' '+opname[op],v,f"{int(a['retries']):,}",f"{100*a['miss_rate']:.2f}%",
                           f"{a['failed_capacity']/a['count']:,.1f}",f"{a['spare']/a['count']:,.1f}",f"{a['requested_per_msg']:,.1f}"]
    text('append8 是 PR #8，deep8 是分组原型，emptyOnly 是 539c985。两种进程组织均使用同一批消息。')
    for folder,label in [('fresh-append','每批独立进程'),('append-account','每个版本一个进程，依次切换配方')]:
        text('#### '+label)
        table(['消息','实现','重试条数','重试率','丢弃 B/条','多留 B/条','申请 B/条'],attempts(folder))
        text('[按类型和整体拆分](raw/controls/'+folder+'/summary.csv)')
    text('常驻进程依次运行 '+ '、'.join(cold_append.profiles)+'，每个类型的大小信息延续到后续批次。即便重试次数相同，输出容量也可能不同。')
    text('### 固定消息内容，仅改变嵌套消息顺序')
    text('用另外 12 批输入比较原始生成顺序、对每个服务的每个嵌套类型分别逆序、在这些位置内独立打乱。其他消息保持原来的位置与字节。Plan10 与 PlanWide 额外嵌套均占 10%，NestedVar 与 NestedWide 全部为嵌套。ShortI32、GroupedMaps、TenLists 各占嵌套的 50%、30%、20%。Wide 外层为 2 至 320 行，其他配方为 2 至 106 行。')
    text('每条消息都从零容量开始追加。下表分母均为 PR #8。“组合”是在五项修复上叠加按包长回收和 539c985。区间取 12 个独立种子中位数的第 3 和第 10 位。每组按相同的 6 种顺序交叉测试。增长与缩小是同组嵌套消息的编码长度变化次数，计入从批尾回到批首的切换。重试率以全部消息为分母。')
    import arrival
    def orders():
        for k in arrival.profiles:
            signal=[r for r in records('controls/arrival','ordering') if r['profile']==k]
            need(len(signal)==12,k)
            def sums(f):return int(sum(r[f] for r in signal))
            def miss(v):return get('controls/fresh-order','summary',profile=k,op='Encode',version=v,kind='Overall')['miss_rate']
            def change(v,op):
                r=get('controls/arrival','seed-summary',profile=k,op=op,base='append8',candidate=v)
                return f"{r['wall']:.3f}× [{r['lo']:.3f}, {r['hi']:.3f}]"
            yield [k, f"{sums('larger'):,} / {sums('smaller'):,}",f"{100*miss('append8'):.2f}% → {100*miss('emptyOnly'):.2f}%",
              change('emptyOnly','Encode'),change('emptyOnly','ReuseEdit'),change('combined','Reuse'),change('combined','ReuseEdit')]
    table(['排列','增长 / 缩小','追加重试率，原版 → 539c985','539c985 编码','539c985 复用读改写','组合复用解码','组合复用读改写'],orders())
    text('[逐批顺序与完整性](raw/controls/arrival/ordering.csv) · [三个版本逐对比较](raw/controls/arrival/seed-summary.csv) · [重试计数](raw/controls/fresh-order/summary.csv)')
    text('### 两个工作协程同时追加')
    text('两个工作协程各解码和编码一批 1,600 条本地合成消息。种子不同，每个协程独占输入、结果和输出缓冲。相同类型的编码程序与容量提示在进程内共用。每组 12 对种子，每对输入以三种实现的六种顺序执行。两版 Go 和两种缓冲逐批核对摘要。')
    text('Service0、Service10、Service20Wide 的额外嵌套分别占 0%、10%、20%。TenRPCWide 全部为十层列表。额外嵌套消息加入业务字段和 Base，启用默认值初始化，在每个服务和类型内随机调整顺序。下表中的组合为五项修复、按包长回收和零容量追加。所有比较都在同样的两个协程下进行。')
    import shared_append
    for compiler,label in [('go126','Go 1.26.12'),('go127','Go 1.27.5')]:
        for mode,title in [('empty','空缓冲'),('hot','足量缓冲')]:
            sub='shared/'+compiler+'-'+mode
            def pair_rows():
                for k in shared_append.profiles:
                    for op in shared_append.ops:
                        def one(a,b):return get(sub,'seed-summary',profile=k,op=op,base=a,candidate=b)
                        def ratio(r):return f"{r['wall']:.3f}× [{r['lo']:.3f}, {r['hi']:.3f}]"
                        a,b,c=shared_append.versions
                        solo,both,increment=one(a,b),one(a,c),one(b,c)
                        tag='追加编码' if op=='Encode' else opname[op]
                        yield [k+' '+tag,ratio(solo),ratio(both),ratio(increment),int(both['faster']),
                               ' → '.join(f"{x:,.0f}" for x in (solo['base_B'],solo['candidate_B'],both['candidate_B']))]
            table([label+' '+title,'539c985 ÷ PR #8','组合 ÷ PR #8','组合 ÷ 539c985','组合胜过 PR #8 的批数','三者分配 B/条'],pair_rows())
            text('[各批对照](raw/'+sub+'/seed-summary.csv) · [原始配对](raw/'+sub+'/by-seed.csv) · [两条请求流](raw/'+sub+'/ordering.csv)')
    text('### 前一条大消息的影响能持续多久')
    text('8b9e019 在 539c985 上加了一条规则。同一长度组内连续八次用量低于预估容量的 7/8 时，把估计降到这八次最大值加少量余量。原有超过估计、低于一半的更新规则继续生效。实际写入仍有边界检查、重新量长和完整重写。')
    text('AfterSpike 每 1,600 条中只有第一条大。Plateau 各组使用相同的 800 条大消息和 800 条小消息，先发一段大消息再发等量小消息，数字表示每一段的条数。每条都有十层列表和 32 行，区别仅是叶子字符串的长度。原始编码分别为 5,585 B 和 3,537 B。前六组是故意构造的边界，末六组沿用混合负载与对照。')
    import decay_study
    def attempts():
        for k in decay_study.profiles:
            samples=[get('controls/fresh-decay','summary',profile=k,op='Encode',kind='Overall',version=v) for v in decay_study.versions]
            def per(column,div):
                return ' → '.join(f"{r[column]/div:,.1f}" for r in samples)
            yield [k,per('retries',len(decay_study.seeds)),per('requested_per_msg',1),per('spare',samples[0]['count'])]
    text('独立进程先执行一批，再计数一批。下表各列的顺序均为 PR #8、539c985、8b9e019。申请容量含重试时丢弃的第一个缓冲。剩余容量只看最终返回的切片。')
    table(['消息分布','每 1,600 条的重试次数','申请容量 B/条','剩余容量 B/条'],attempts())
    text('[逐类重试计数](raw/controls/fresh-decay/summary.csv) · [逐批内容与次序](raw/controls/decay-empty/ordering.csv)')
    text('计时独立运行，每个种子先汇总六种顺序，以八个种子中的中位数报告吞吐，方括号给出这些中位数的最小值与最大值。分配量为实际测得的堆分配。')
    for mode,label in zip(decay_study.modes,('空缓冲','足量缓冲')):
        key='controls/decay-'+mode
        def decay_rates():
            for k in decay_study.profiles:
                for op in decay_study.ops:
                    def v(a,b):return get(key,'seed-summary',profile=k,op=op,base=a,candidate=b)
                    def f(r):return f"{r['wall']:.3f}× [{r['lo']:.3f}, {r['hi']:.3f}]"
                    a,b,c=decay_study.versions
                    first,second,pair=v(a,b),v(a,c),v(b,c)
                    yield [k+' '+opname[op],f(first),f(second),f(pair),int(pair['faster']),
                           ' → '.join(f"{x:,.0f}" for x in (first['base_B'],first['candidate_B'],second['candidate_B']))]
        table([label,'539c985 ÷ 原版','8b9e019 ÷ 原版','8b9e019 ÷ 539c985','8b9e019 快于 539c985 的种子数','三者分配 B/条'],decay_rates())
        text('[按批对照](raw/'+key+'/seed-summary.csv) · [各批结果](raw/'+key+'/by-seed.csv) · [边界与并发检查](raw/'+key+'/checkptr.log)')
    text('### 仓库原版 BenchmarkArchetypes')
    text('直接从 PR #8 导出测试文件并核对 SHA-256。每次复用相同的样本构造逻辑，Map 字节顺序可不同。每个实现分别通过了 15 组回读检查。固定一核，每轮每个版本单独启动一个进程，六种实现各占每个位置两次。每个样本每项设置 150 ms。下表以 PR #8 为分母。12 轮重复测量相同样本，方括号内为排序后的第 3 到第 10 位，只描述波动。')
    text('表中的“按包长”和“按行数”都已包含五项修复。最后一列同时包含五项修复、按包长回收和 539c985。AppendObject 的前置步骤分配了充足空间，计时段不触发零容量逻辑。等条数一行按每轮各样本的平均耗时计算，未实测混排切换。')
    import archetypes
    for version,tool in (('go126','Go 1.26.12'),('go127','Go 1.27.5')):
        base_path='archetypes/'+version
        text('#### '+tool)
        for operation in archetypes.ops:
            def fixture_rows():
                for k in archetypes.profiles+['EqualCount']:
                    row=['等条数估算' if k=='EqualCount' else k]
                    for choice in list(archetypes.variants)[1:]:
                        a=get(base_path,'summary',base='release8',candidate=choice,op=operation,profile=k)
                        row.append(f"{a['gain']:.3f}× [{a['low3']:.3f}, {a['high3']:.3f}]")
                    yield row
            table([operation,'五项修复','按包长','按行数','仅 539c985','按包长和 539c985'],fixture_rows())
        text('[配对倍率和分配量](raw/'+base_path+'/summary.csv) · [逐进程读数](raw/'+base_path+'/measurements.csv) · [完整顺序与构建信息](raw/'+base_path+'/settings.json)')
    text('### 使用原行复用候选的独立对照')
    text('这里两侧使用同一份候选，左侧量长后写入，右侧用 AppendObject。热缓冲足够大。空缓冲每条从零开始。1 KiB 轮换 8 个槽位，扩容后不会让下一圈的槽位变大。三列来自独立批次，各自只在列内配对。')
    writers=[('write',('accepted','appendAccepted')),('buffers',('sizeNil','appendNil')),('buffers',('size1K','append1K'))]
    table(['配方','热缓冲编码','空缓冲编码','1 KiB 编码','热缓冲复用读改写','空缓冲复用读改写','1 KiB 复用读改写'],
          ([k]+[fmt(exp,k,op,pair) for op in ('Encode','ReuseEdit') for exp,pair in writers] for k in families+('Long',)))
    text('服务端完整解码一个独立的小请求，编码一条混合响应。客户端执行相反的工作。仅计编解码。这里普通解码会产生独立对象。')
    table(['配方','同调用服务端','同调用客户端','只换追加服务端','只换追加客户端'],
          ([k]+[fmt('exchange',k,op,pair,True) for pair in [('release8','accepted'),('accepted','appendAccepted')] for op in ('Server','Client')]
           for k in mixed+('Groups','Ten','Long')))
    links('write','buffers','exchange')
    text('### 追加写入时怎样减少重试')
    text('仅比较 AppendObject 的几个实现。按宽度预测使用根结构体中第一个带标签的直接切片或表的长度，按长度的二进制位数为同一类型分组，只记录数字。提前量长只在有初始缓冲且预计容量不够一半时触发。前者改变初始容量，后者试图避免写到中途才发现放不下。两个方案都在当前调用内完成编码。')
    def capacities():
        for k in families+('Long',):
            for n,path,base,options in [
                (0,'nil-hints','appendNil',[('width','splitNil','按宽度')]),
                (1024,'cap-hints','append1K',[('width','split1K','按宽度'),('preflight','check1K','提前量长'),('combined','both1K','两者')])]:
                a=get('advice','summary',profile=k,scratch=n,policy='current')
                for mode,variant,name in options:
                    b=get('advice','summary',profile=k,scratch=n,policy=mode)
                    x,y=(info(path,k,v,'Encode') for v in (base,variant))
                    yield [k+' '+str(n)+' B',name,fmt(path,k,'Encode',(base,variant),True),
                           f"{x['B']:,.0f} → {y['B']:,.0f}",
                           f"{a['retry_pct']:.2f}% → {b['retry_pct']:.2f}%",f"{b['checked_pct']:.2f}%",
                           f"{a['unused_new_cap_B']:,.0f} → {b['unused_new_cap_B']:,.0f}"]
    table(['配方和起始容量','策略','追加吞吐与区间','分配 B/条','重试','提前量长','新缓冲剩余 B/条'],capacities())
    text('重试、提前量长和新缓冲剩余量来自[独立的插桩实验](raw/advice/summary.csv)，均按所有消息计。分配量来自计时实验，包含扩容后丢弃的缓冲和分配器取整。三列不能互相替代。')
    links('nil-hints','cap-hints')

    text('## 6. 版本、并发和独立进程波动')
    text('每个单元格都是同一个 Go 版本下 PR #8 与候选的配对结果。前两列使用相同输入和较短的计时窗口。双协程组每个工作协程独占自己的消息批次和解码器，只用两个允许的逻辑核。')
    table(['配方与操作','Go 1.26.12','Go 1.27.5','Go 1.26 双协程'],
          ([k+' '+opname[o]]+[fmt(s,k,o,ci=True) for s in ('accept','clean127','concurrent')]
           for k in families for o in ('Decode','Reuse','ReuseEdit')))
    text('同一二进制启动两个独立进程。四个进程共享相同合成输入，各组 24 轮遍历四个进程的所有顺序。前两列分别比较同一文件在两个进程间的差异。合并列逐轮用两个 PR #8 进程的总耗时除以两个候选进程的总耗时。')
    def replica_rows():
        for r in records('controls/replicas','replicas'):
            yield [r['profile']+' '+opname[r['op']]]+[f"{r[k]:.3f}× [{r[k+'_low']:.3f}, {r[k+'_high']:.3f}]" for k in ('control8','controlCandidate','pooled')]
    table(['配方与操作','PR #8 对自身','候选对自身','两个进程合并的 PR #8 → 候选'],replica_rows())
    text('相同二进制的差异可以估计这一轮的环境波动。它无法排除构建时代码布局、数据局部性等其他影响。初次 Go 1.27.5 运行的 3947 种子中，Long 与 Matrix 的部分窗口和一次短时预检重合。上表使用完整隔离复测 clean127。')
    links('accept','clean127','concurrent','controls/replicas')
    text('### 分开测量存储修复和性能优化')
    text('从同一个 PR #8 提交分别应用纯基准、第一阶段、第一阶段加后续优化。每批 1,000 条，每种输入 4 个种子各 6 轮。每轮三个进程都跑完相同的操作。三个阶段的测试与文档相同，完整源码与 Git 逐项核对。')
    table(['配方与阶段']+[opname[o] for o in ops],
          ([k+' '+label]+[fmt('controls/stages',k,o,pair) for o in ops]
           for k in ('Fleet','Plus20','Groups','Ten','OneI32') for label,pair in [('先修复',('test8','safe8')),('再优化',('safe8','full8')),('合计',('test8','full8'))]))
    links('controls/stages')
    text('## 7. 历史进展和十倍预算')
    text('这里的 PR #6 取自 22a872f，库文件按该提交核对。使用相同的新测试入口。该版在 ShortI32 的兼容性预检报错，读取 29 / 5,869 字节，因此只保留三版都能完成的四种配方。不能将失败样本或旧基线的收益并入 PR #8 之后的增量。')
    table(['配方与基线']+[opname[o] for o in ops],
          ([k+' '+label]+[fmt('samecalls',k,o,pair) for o in ops]
           for k in ('Fleet','Long','Groups','Ten') for label,pair in [('6 → 8',('legacy6','release8')),('8 → 候选',('release8','accepted')),('6 → 候选',('legacy6','accepted'))]))
    text('下表使用单独的成本实验。编码和普通解码各取 PR #8 同批耗时的十分之一作为预算。拷贝已经给出完整报文。查表已知两个正确的键，读两遍。建表已知两个键值对，仅创建独立 Go 表。三个小实验都没有完成全部编解码。相对预算的倍数按配对原始记录计算。')
    def budget_rows():
        for k in mixed+('Long',):
            item=lambda op:get('budget','summary',version='base',profile=k,operation=op)
            yield [k,f"{item('Encode')['ns']/10:.1f}",f"{item('Copy')['ns']:.1f}",
                   f"{item('Lookup')['ns']:.1f} / {item('Lookup')['times_10x_budget']:.2f}×",
                   f"{item('Decode')['ns']/10:.1f}",f"{item('Build')['ns']:.1f} / {item('Build')['times_10x_budget']:.2f}×"]
    table(['配方','编码预算 ns','拷贝 ns','查两遍 ns / 预算','解码预算 ns','建表 ns / 预算'],budget_rows())
    text('这项测量给出当前 Go 实现的成本量级，并不能证明其他算法的下界。例如一次遍历、减少查表或改进编译器仍可能改变预算。成本表和主实验分别计量，不能拿两行中位数相减来拆分开销。')
    links('samecalls')
    text('[旧版预检失败记录](raw/legacy6-incompatible.log) · [预算原表](raw/budget/summary.csv) · [按输入耗时占比估算的灵敏度模型](raw/impact.csv)')
    text('## 8. 哪些编码实验经得起换样本')
    text('下表每列都相对于同一套候选库的标准编码路径。分组循环合并外层键、行头和内层字符串表处理。分组加短键在单次调用内部保存两个短键的长度和前缀。列表加短键直接处理表列表。换键长度时把一个键从 4 字节改成 7 字节，同时将对应的值缩短 3 字节。已核对输入和写回总量相同。')
    def stock_rows():
        for study,ch,suffix in (('stock','原始',''),('stock-key','较长键','long'),('stock-shape','变长','volume')):
            names=('accepted','loopFold','loopPacked','loopRows')
            if suffix:names=tuple(suffix+n[0].upper()+n[1:] for n in names)
            profiles=json.loads((raw/study/'plan.json').read_text())['profiles'].split(',')
            for k in profiles:
                yield [ch+' '+k]+[fmt(study,k,'Encode',(names[0],v)) for v in names[1:]]+[fmt(study,k,'ReuseEdit',(names[0],names[2]))]
    table(['输入','分组循环编码','分组加短键编码','列表加短键编码','分组加短键复用读改写'],stock_rows())
    text('以下实验使用单独的 Go 构建视图读取特定小表的内部槽位。前两列在相同写法下比较编译路径，第三列同时改变调用方式和编译路径。所有原型独立于交付补丁。')
    table(['配方','双遍写入 → 双遍只读实验','追加 → 追加只读实验','双遍写入 → 追加只读实验','双遍复用读改写 → 追加只读实验'],
          ([k,fmt('joined',k,'Encode',('accepted','joinedRead')),fmt('joined',k,'Encode',('appendAccepted','joinedAppend')),
            fmt('joined',k,'Encode',('accepted','joinedAppend')),fmt('joined',k,'ReuseEdit',('accepted','joinedAppend'))]
           for k in mixed+('Long','Groups','Ten')))
    text('历史分组编码实验的单项倍率相对于 PR #6，Go 1.26.12 为 '+fmt('grouped','Groups','Encode',('pr6','foldprobe'),True)+'，Go 1.27.5 为 '+fmt('group127','Groups','Encode',('pr6g127','foldprobeg127'),True)+'。单独看 Go 1.27.5 的 PR #8 到同一只读原型，倍率为 '+fmt('group127','Groups','Encode',('baseg127','foldprobeg127'),True)+'。这些结果依赖特定的编译器版本和小表布局。')
    links('stock','stock-key','stock-shape','joined','grouped','group127')
    text('[等字节与不同输入摘要](raw/stock-key/equal.csv) · [Go 工具链研究建议](PROPOSAL.md)')
    text('## 9. 对象留存和周期性开销')
    text('第一个实验关注底层数组和表。先把外部分配的大存储裁到很小，再连续替换为小消息。表中为每个目标额外存活的 KiB，5 次独立运行的中位数。旧版指存在隐藏数组风险的实验提交 c807b20。')
    def held():
        for r in records('expiry-hidden','summary'):
            if r['case']=='control':continue
            old=get('hidden','summary',version='delivery',case=r['case'])
            yield [r['case'],f"{old['after_1024_B']/1024:.1f}"]+[f"{r[k]/1024:.1f}" for k in ('after_1_B','after_68_B','after_1024_B')]
    table(['情形','旧版 1,024 次后','候选 1 次后','候选 68 次后','候选 1,024 次后'],held())
    text('在每个目标的固定调用位置上采样。第 64 次列会包含部分存储更新。P99 比较受 GC 和调度影响，不能直接外推为线上尾延迟。单位为微秒。')
    def renewal():
        for k in ('GroupedMaps','TenLists','WideMaps'):
            for v in ('release8','accepted'):
                def measure(phase,pct):
                    x=get('expiry-delay','summary',version=v,profile=k,phase=phase)
                    return f"{x[pct]/1000:.2f}"
                yield [k+' '+v]+[measure(phase,kp) for kp in ('p50_ns','p99_ns') for phase in ('normal','renew')]
    table(['输入和版本','平时 P50','第 64 次 P50','平时 P99','第 64 次 P99'],renewal())
    text('第二个实验只看解码器自己的字节缓冲。预热一条 128 KiB 二进制载荷，接着处理 8,192 条消息，普通字段 96 B。固定 64、固定 256 和自适应收缩均为隔离实验。每格依次列出末尾缓冲大小 KiB 和每条分配字节。周期恰好整除总条数时，最后一条是大消息。')
    def arena_rows():
        for period in (0,16,64,65,96,128,256,257,512,1024):
            line=[str(period) if period else '无后续大消息']
            for v in ('accepted','arena64','arena256','arenaAdaptive'):
                r=get('arena-spikes','summary',version=v,period=period,normal_size=96)
                line.append(f"{r['ending_arena']/1024:.0f} / {r['allocated_B']:.1f}")
            yield line
    table(['大消息间隔','当前候选','固定 64','固定 256','自适应'],arena_rows())
    text('[底层数组](raw/expiry-hidden/summary.csv) · [多目标轮换](raw/expiry-hidden/cadence.csv) · [独立字节缓冲](raw/expiry-heap/summary.csv) · [位置采样](raw/expiry-delay/summary.csv) · [收缩实验](raw/arena-spikes/summary.csv)')
    text('## 10. 预热后 CPU 时间用在何处')
    text('每个版本每项用两个独立种子，每次在预热、输入校验和主动 GC 后采样 4 秒。下表按 pprof 的 flat 样本归类。每个样本只计算一次，列出主要类别，余项在原表中。表和哈希包括 Go 表函数及若干哈希函数。收集器只含能辨认的相关符号。JIT 代码可能进入无法归属的外部样本。记录的是整个进程在采样时的粗略占比，不能从占比单独推断某个函数加速或减速。')
    def cpu_rows():
        for r in records('cpu','summary')+records('skew-cpu','summary'):
            yield [r['profile']+' '+opname[r['op']],r['version']]+[f"{r[k+'_pct']:.1f}%" for k in ('tables','allocator','collector','reuse_helpers','other_codec','external')]
    table(['配方与操作','版本','表和哈希','分配器','收集器','复用辅助','其余 codec','外部'],cpu_rows())
    text('[采样归类原表](raw/cpu/summary.csv) · [行数变化诊断](raw/skew-cpu/summary.csv) · [归类规则](sample_cpu.py) · [采样入口](extra/cpu_scope_test.go)')
    text('更多原型与完整对照可在 [离线交互报告](analysis.html) 查看。复现方式见 [运行手册](RUNBOOK.md)。')
    return '\n'.join(lines)

if __name__=='__main__':(E/'FINDINGS.md').write_text(build(),encoding='utf-8')

