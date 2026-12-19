"""Create a dependency-free interactive report. Only measured samples are selectable."""
import csv,json
from pathlib import Path
lab=Path(__file__).resolve().parent
def read(path):
    def field(x):
        if x=='':return None
        try:return float(x)
        except ValueError:return x
    with path.open(newline='') as f:
        return [{k:field(v) for k,v in r.items()} for r in csv.DictReader(f)]
def generate():
    raw=lab/'raw'
    sections={
        'confirm/go126':'复核 · PR #8、原行复用和按长度调整复用 · Go 1.26',
        'replication/go126':'按行数回收 · 12 个种子的逐轮记录 · Go 1.26',
        'replication/go127':'按行数回收 · 12 个种子的逐轮记录 · Go 1.27',
        'confirm/go127':'复核 · PR #8、原行复用和按长度调整复用 · Go 1.27',
        'confirm/ordinary':'复核 · 编码、独立解码、普通读改写',
        'sustained':'原行复用 · 长窗口下的 PR #8 与 b74890f',
        'accept':'短窗口对照 · PR #8 与 b74890f',
        'controls/stages':'评审顺序 · PR #8、存储修复、完整候选',
        'controls/replicas':'对照 · 两个进程使用完全相同的二进制',
        'clean127':'短窗口对照 · Go 1.27.5 独立复测',
        'geometry':'等字节对照 · 嵌套容器的尺寸与键数',
        'controls/cleanup':'内存 · 清空同一数组里未被复用的叶子元素',
        'controls/itemcap':'实验 · 大列表之后减少内部表的回收',
        'controls/linear':'实验 · 按字段类型展开结构体列表解码',
        'controls/items':'实验 · 字符串列表和小表合在一行处理',
        'controls/signal':'反例 · 只改变未知字段的长度',
        'controls/static':'生成 Go 循环 · 完整量长写入',
        'controls/staticappend':'生成 Go 循环 · 直接追加',
        'controls/challenge':'反例 · 包长固定为 64 KiB，或只有已知字段变长',
        'controls/payload':'编码复测 · 不同键类型共用列表写入函数',
        'controls/flat':'量长与写入 · 将叶子结构体的分派移出循环',
        'controls/decay-empty':'连续小消息后下调容量 · 空缓冲',
        'controls/decay-hot':'连续小消息后下调容量 · 足量缓冲',
        'controls/arrival':'顺序敏感度 · 同类嵌套消息原序、逆序及打乱',
        'controls/cold-empty':'零容量追加提示 · 从空缓冲开始',
        'controls/cold-fixed':'零容量追加提示 · 1 KiB 缓冲轮换',
        'controls/cold-hot':'零容量追加提示 · 足量缓冲',
        'controls/deep-empty':'十层列表 · 空缓冲 · 在单元素列表内继续找行数',
        'controls/deep-fixed':'十层列表 · 1 KiB 轮换 · 在单元素列表内继续找行数',
        'controls/deep-hot':'十层列表 · 足量缓冲 · 在单元素列表内继续找行数',
        'controls/roothint':'行数提示 · 初始化前限制旧行的回收',
        'controls/schema':'同一批字节 · 已知字段、默认初始化与 RPC Base',
        'controls/demand':'反例 · 把相同的未知字段移到最前面',
        'controls/listorder':'只改列表顺序 · 一份输入交替或成组',
        'controls/route':'调用方式 · 把长短列表都填充到 16 KiB',
        'controls/routejoin':'调用方式 · 固定策略比较版本，固定版本比较策略',
        'controls/listbands':'调用方式 · 只为列表保留第二个目标',
        'controls/guardparts':'拆解 · 按大小跳过旧行与新行直接填充',
        'controls/slots':'调用方式 · 按输入长度选目标',
        'controls/screen':'行数波动 · 拒收和部分接收旧容器',
        'controls/decision':'行数波动 · 尺寸变化与短行匹配',
        'exchange':'调用策略 · 一次请求和响应的单侧工作',
        'controls/capacity-empty':'独立核对 · 空缓冲的量长、追加与容量提示',
        'controls/capacity-fixed':'独立核对 · 1 KiB 轮换的量长、追加与容量提示',
        'controls/capacity-hot':'独立核对 · 足够容量的量长、追加与容量提示',
        'buffers':'写入 · 每次新分配或轮换 1 KiB 缓冲',
        'stock':'标准 Go 编码 · 三种分组与短键循环',
        'stock-key':'标准 Go 编码 · 键更长但总字节不变',
        'stock-shape':'标准 Go 编码 · 改变行长与内层表项数',
        'samecalls':'历史对照 · PR #6、PR #8、当前候选',
        'attached':'实验 · 一起回收单元素行和内层表',
        'attached-shape':'实验 · 改变行长后的回收策略',
        'nil-hints':'实验 · 空缓冲下按容器宽度预估',
        'cap-hints':'实验 · 1 KiB 空间不足的预判',
        'concurrent':'主结果 · 两个工作协程',
        'mixed':'调用策略 · 混合使用普通和复用解码',
        'write':'调用策略 · 量长写入与 AppendObject',
        'arena':'实验 · 大消息过后的字节缓冲收缩',
        'steady':'调用策略 · 延长计时与独立种子',
        'stress':'负载变化 · 服务配比、突发、未知字段与换键',
        'larger':'负载变化 · 每批 16,000 条消息',
        'accept127':'复核记录 · Go 1.27.5 初测，部分窗口与预检重叠',
        'rootage':'内存 · 按目标分批替换的取舍',
        'guarded':'内存 · 按调用次序替换的局限',
        'delivery':'前序 c807b20 · 存在留存风险',
        'delivery127':'前序 c807b20 · Go 1.27.5',
        'dualDelivery':'前序 c807b20 · 两个工作协程',
        'policy':'前序 c807b20 · 混合使用两种解码',
        'append':'前序 c807b20 · 追加与两次遍历',
        'joined':'只读工具链实验 · 与单次追加交叉对照',
        'words':'标准 Go 实验 · 短键写入与分组循环',
        'fresh127':'Go 1.27.5 · 普通解码拆分复核',
        'fresh':'普通解码 · 列表头、复用判断和子项调用',
        'waves':'内存 · 分批替换与集中替换',
        'rotation':'内存 · 集中与分散替换',
        'guard':'内存 · 限制旧表条目数',
        'track':'内存 · 额外跟踪与周期替换',
        'repeat127':'Go 1.27.5 · 前序普通解码回退复核',
        'final':'前序 906a001 · PR #8 与完整读改写',
        'final127':'前序 906a001 · Go 1.27.5 复测',
        'parallel':'前序 906a001 · 双协程复测',
        'curve':'分组 Map · 宽度、行长和键数',
        'typed':'结构体行 · 应用内循环与独立回收实验',
        'main':'前序 · 三项修复与短字符串候选',
        'toolchain':'隔离工具链 · 两项小表的读取与创建',
        'group':'隔离工具链 · 表项与分组读取',
        'encoding':'小 Map 只读实验 · 单工作协程',
        'edit':'探索 · 复用后修改和写回',
        'dualedit':'探索 · 两个工作协程',
        'stack':'探索 · 内联栈改为 16 帧',
        'recycling':'深层容器 · 复用旧行',
        'group127':'Go 1.27.5 · 分组编码复核',
        'grouped':'分组小 Map · 四种键名模式与混合',
        'groupmix':'分组循环 · 混合负载',
        'sizing':'结构体列表 · 量长路径',
        'prefix':'短字符串复制 · 复核',
        'distribution':'字符串长度分布 · 敏感度',
        'release':'Go 1.27.5 · 版本复核',
        'dual':'并发 · 两个工作协程',
        'rpc':'请求和响应 · 单侧编解码',
        'history':'历史对照 · PR #6 至本轮',
        'varied':'相同字节量 · 打散标签数量',
        'isolate':'两项字符串优化 · 分开比较',
        'stream':'长字符串列表 · 不同复制方式',
        'fastcopy':'长字符串列表 · 定长复制',
        'binding':'同键合并分配 · 有额外内存滞留',
        'names':'跨请求记住短键 · 键名稳定',
        'namechange':'跨请求记住短键 · 键名变化',
        'leaf':'简单子对象 · 分离大值',
    }
    sources={}
    for name,title in sections.items():
        folder=raw/name
        if not (folder/'gains.csv').exists():continue
        plan=json.loads((folder/'plan.json').read_text())
        sources[name]=dict(label=title,counts=len(plan['seeds'].split(',')),rounds=plan['rounds'],
            workers=plan['workers'],scale=plan['scale'],batch=plan['config']['batch'],results=read(folder/'gains.csv'),stats=read(folder/'stats.csv'))
    stability={}
    for item in read(raw/'stability.csv')+read(raw/'confirm/stability.csv'):
        key='/'.join(item[k] for k in ['study','base','candidate','op'])
        stability.setdefault(key,[]).append({k:item[k] for k in ['profile','windows','seeds','seed_wins','seed_min','seed_max','base_first','candidate_first','base_no_gc','candidate_no_gc','total_gain']})
    payload=dict(studies=sources,review=read(raw/'confirm/directions.csv'),lifetime=read(raw/'controls/lifetime/summary.csv'),horizon=[dict(r,toolchain=version) for version,name in [('1.26.12','horizon'),('1.27.5','horizon127')] for r in read(raw/name/'summary.csv')],spikes=read(raw/'arena-spikes/summary.csv'),advice=read(raw/'advice/summary.csv'),stability=stability,volume=read(raw/'geometry/profiles.csv'),ownership=read(raw/'mixed/ownership.csv'),steady=read(raw/'steady/ownership.csv'),renewal=read(raw/'expiry-delay/summary.csv'),memory=read(raw/'hidden/summary.csv')+read(raw/'expiry-hidden/summary.csv'),cadence=read(raw/'hidden/cadence.csv')+read(raw/'expiry-hidden/cadence.csv'),impact=read(raw/'impact.csv'),budget=read(raw/'budget/summary.csv'))
    points=[]
    for label,compiler in [('1.26.12','go126'),('1.27.5','go127')]:
        group=raw/'replication'/compiler
        per=read(group/'by-seed.csv')
        for r in read(group/'seed-summary.csv'):
            seeds=[[int(x['seed']),x['wall']] for x in per if all(r[k]==x[k] for k in ('profile','base','candidate','op'))]
            if len(seeds)!=12:raise ValueError((r['profile'],seeds))
            points.append(dict(r,compiler=label,dots=seeds))
    payload['validation']=points
    payload['writer']=[dict(r,mode=mode) for mode in ('hot','empty','fixed')
        for r in read(raw/('controls/capacity-'+mode)/'seed-summary.csv')]
    payload['cold']=[dict(r,mode=mode) for mode in ('empty','fixed','hot')
        for r in read(raw/('controls/cold-'+mode)/'seed-summary.csv')]
    payload['events']=[dict(r,history=key) for key in ['fresh-append','append-account']
            for r in read(raw/'controls'/key/'summary.csv') if r['kind']=='Overall']
    payload['order']=[r for r in read(raw/'controls/arrival/seed-summary.csv') if r['base']=='append8']
    payload['orderEvents']=[r for r in read(raw/'controls/fresh-order/summary.csv') if r['kind']=='Overall']
    payload['shared']=[dict(r,mode=mode,go=go) for go in ('go126','go127') for mode in ('empty','hot')
                       for r in read(raw/'shared'/(go+'-'+mode)/'seed-summary.csv')]
    payload['flow']=[]
    for r in read(raw/'controls/arrival/ordering.csv'):
        payload['flow'].append({k:r[k] for k in ('profile','nested','larger','smaller','equal')})
    payload['archetypes']=[dict(r,go=go) for go in ('go126','go127') for r in read(raw/'archetypes'/go/'summary.csv')]
    focus=[]
    for action,title in [('Encode','先量长再编码'),('Decode','普通解码'),('Reuse','复用解码'),('ReuseEdit','复用解码、修改并写回')]:
        row_data=next(r for r in points if r['profile']=='Plan10' and r['op']==action and
                      r['compiler']=='1.26.12' and r['base']=='release8' and r['candidate']=='countRows')
        hint='区间跨过 1' if row_data['lo']<=1<=row_data['hi'] else ('整体加快' if row_data['lo']>1 else '整体变慢')
        focus.append(f'<div><b>{title}</b><strong>{row_data["wall"]:.3f}×</strong>'
                     f'<span>种子区间 {row_data["lo"]:.3f}–{row_data["hi"]:.3f} · {hint}<br>'
                     f'每条 {row_data["base_ns"]:,.0f} → {row_data["candidate_ns"]:,.0f} ns，'
                     f'分配 {row_data["base_B"]:,.0f} → {row_data["candidate_B"]:,.0f} B</span></div>')
    js=json.dumps(payload,ensure_ascii=False,separators=(',',':')).replace('</','<\\/')
    primary=sources["confirm/go126"]
    def row(k,op):
        source=sources["confirm/ordinary"] if op in ("Decode","Encode","EditWrite") else primary
        return next(x for x in source["results"] if x["profile"]==k and x["op"]==op and x['base']=='release8' and x['candidate']=='revised')
    def alloc(k,v):
        return next(x['allocs'] for x in primary["stats"] if x["profile"]==k and x["version"]==v and x["op"]=="Reuse")
    x,y=row('Plus20','Reuse'),row('Plus20','ReuseEdit')
    cards=[f'<div><b>混合流量 · 20% 额外嵌套</b><strong>{x["wall_gain"]:.2f}×</strong><span>全部复用时的解码吞吐。连同修改和写回为 {y["wall_gain"]:.2f}×。无额外嵌套的 Fleet 复用解码为 {row("Fleet","Reuse")["wall_gain"]:.2f}×。</span></div>']
    for k,title in (("GroupsWide","长尾分组小 Map"),("TenWide","长尾十层列表")):
        x,y=row(k,'Reuse'),row(k,'ReuseEdit')
        cards.append(f'<div><b>{title} · 复用解码</b><strong>{x["wall_gain"]:.2f}×</strong><span>每条平均分配从 {alloc(k,"release8"):.1f} 次变为 {alloc(k,"revised"):.1f} 次。包含修改和写回后为 {y["wall_gain"]:.2f}×。</span></div>')
    def interval(op):
        rates=[row(k,op)['wall_gain'] for k in ('Fleet','Plus5','Plus20')]
        return f'{min(rates):.2f}–{max(rates):.2f}×'
    cards.append(f'<div><b>三档混合 · 普通解码</b><strong>{interval("Decode")}</strong><span>量长并写入为 {interval("Encode")}。三档均未达到十倍吞吐目标。</span></div>')
    page=(lab/'dashboard.html.in').read_text().replace('__DATA__',js).replace('__CARDS__',''.join(cards)).replace('__FOCUS__',''.join(focus))
    (lab/'analysis.html').write_text(page)
if __name__=='__main__':generate()
