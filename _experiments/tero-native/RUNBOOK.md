# 用本地合成负载复核 Tero

无需公司流量、线上 IDL、日志或凭据。只需改配比、运行并看本地报告时，可用独立模拟器和 [精简指南](SIMULATOR.md)。在解压后的实验目录执行命令。可以直接用浏览器离线打开 [analysis.html](analysis.html)。查看数据不需要安装 Go。

## 1. 自定义服务比例

计时程序使用 Linux 的 CPU 亲和性，需要 Git、tar、taskset、Python 3.9+、Go 和仓库原有的 Go 模块依赖。本轮标准环境是 Linux amd64、Go 1.26.12。Go 自行按 go.mod 和 go.sum 查找依赖。缓存齐全的内网机器可设 `GOPROXY=off`。标准实验不用修改 Go 工具链。每次指定一个全新的输出目录。精简包包含两个标准构建的源码和计时程序。完整包另有 [配对数据表](FINDINGS.md)、Git 补丁和研究原型。

```sh
LAB=$(pwd)
OUT=$(mktemp -d)
python3 -B simulate.py "$OUT/check" --smoke
python3 -B simulate.py "$OUT/service" \
  --weights 48,24,8,20 --shapes 60,20,20 --batch 1600 \
  --reuse 0,25,50,75,100,OnlyNested,OnlyGroups,EscapeNested \
  --geometry varied --keys mixed --writer both --scale 12
```

第一条只验证构建、输入一致性、调用和结果记录。第二条按同一批消息、同一顺序真实调用两个版本。它包含多个策略和 4 份独立构建，耗时会明显长于冒烟测试。若只测当前调用方式，可去掉 `--writer both`。

| 参数 | 含义 |
|---|---|
| `--weights` | 按消息条数指定网关、列表、批处理、额外嵌套的相对权重。默认 48,24,8,20 为 Plus20。输入 60,30,10,0 对应 Fleet |
| `--shapes` | 依次是 i32 短结构体列表、分组 Map、十层列表在额外嵌套中的权重 |
| `--reuse` | 数字按请求随机抽取，向下取整。OnlyNested 只复用三种额外嵌套，OnlyGroups 只复用分组 Map 和十层列表，EscapeNested 让三种嵌套均使用独立结果 |
| `--geometry` | fixed 保留原始形状。even、varied、wide、skew 按同一服务每 16 条同类消息配平字节数。最后的不完整块可能改变总量 |
| `--keys` | mixed 包含 stable、alternate、phase、churn，可单选。只改变合成属性表的键名规律 |
| `--spread` | 对普通结构体列表内部的属性键值对重新分组，保持总量 |
| `--burst`、`--evolve` | 同类消息分块大小，及加入未知字段和重排字段的消息百分比 |
| `--writer` | sized 为先量长后写入，append 使用 AppendObject，both 交叉比较两种方法。默认准备足够大的可复用输出缓冲 |
| `--buffer` | hot 复用足量缓冲，0 每次从空缓冲开始。正整数指定固定槽位的字节数，八个槽位轮换使用。两种非默认方式均保留最近八次写入的结果 |
| `--scale` | 增大每个计时窗口遍历的批数。混合负载的短窗口可能恰好没有触发 GC |
| `--candidate` | `rows` 为原行复用 b74890f，`guard` 按输入大小判断是否回收旧行，对应 ea0bc37，`count` 在读到容器头后按行数限制回收，对应 f85b805。基线始终是 PR #8 |
| `--schema` | plain 使用原始结构，solo、scalar、init、rpc 在相同的扩展消息上分别只识别行容器、识别标量、增加 InitDefault、再识别 Base。含 view 的配置使用随包模拟器运行 |
| `--unknown` | `none` 保持原样，`pad` 给同类型的第 2、4、6 等条额外嵌套输入填充 16 KiB，`front` 和 `tail` 在填充的基础上，还给全部额外嵌套消息前置或后置 7 B 未知字段 |
| `--targets` | `one` 每类一个目标。`bytes` 按 4 KiB 分流，`count` 探测列表长度，以 32 项分流。两种双目标方式仅适用于允许复用的结构体指针列表 |
| `--seeds`、`--rounds` | 指定逗号分隔的正整数种子和每批重复轮数。正式测量使用至少 6 个不同种子时另有按种子汇总的表 |
| `--resume` | 在原机用原命令追加此选项。核对源码、计时条件和配方后保留完整批次，重测未完成批次 |
| `--workers`、`--cpu` | 每个工作协程有自己的批次、解码器、目标和缓冲。默认单协程。双协程可用 `--workers 2`，也可另外指定两个允许使用的逻辑核 |
| `--config-only` | 只写 config.json。若拿它去直接跑 Go 基准，按策略选择解码器的逻辑由 simulate.py 加入，普通 Go 基准仍按路径分别计量。含 `unknown` 的配方要用随包模拟器运行 |

`result.html` 显示本次配比、倍率、分配量以及自动 GC 次数为零的窗口数。运行 `python3 -B check_cli.py "$OUT/service"` 可从记录重算本次输出。工具生成测试程序时先核对两个库的源码摘要，再分别验证同一写法下的测试入口完全相同。摘要保存在 identities.json。

`workload.csv` 给出每个种子实际的服务和类型占比。分别按 ByService 或 ByType 查看，两个分组各自加总到 100%。`comparison.csv` 记录倍率、单条纳秒、消息每秒、分配量和复用覆盖率。编码对照只在第一组中展示一次，其余策略的计时记录仍在 gains.csv。双遍写入时，版本列中的 release8 对应 PR #8，accepted、revised、countRows 依次对应三种候选。追加写入的对应版本是 append8、appendAccepted、appendRevised、appendCount。两种写法都验证实际输出长度。`Reuse` 和 `ReuseEdit` 在这个命令里是按策略混合执行，R0 全部使用普通解码。两组编辑都在返回的可修改对象上完成。

复用前先核实生命周期。同一个解码器的下次 DecodeObject 或 Reset 之后，前一条消息中的普通字符串和二进制切片不再保证有效。带 nocopy 标签的字段继续引用输入。禁止并发共享一个解码器。目标内已有的容器应由调用方独占。

## 2. 复现本报告中的实验

```sh
python3 -B rerun.py accept "$OUT/first" --smoke
python3 -B rerun.py sustained "$OUT/primary"
python3 -B rerun.py accept "$OUT/short"
python3 -B rerun.py mixed "$OUT/mixed"
python3 -B rerun.py geometry "$OUT/shape"
python3 -B replay_rows.py screen "$OUT/screen"
python3 -B replay_rows.py decision "$OUT/decision"
python3 -B rerun.py buffers "$OUT/buffers"
python3 -B rerun.py samecalls "$OUT/history"
python3 -B horizon.py "$OUT/windows"
# 将下方路径改为本机 Go 1.27.5 的 bin 目录，保持逻辑核及输入与上一次一致。
PATH="/path/to/go1.27.5/bin:$PATH" python3 -B horizon.py "$OUT/windows127"
python3 -B replicas.py "$OUT/replicas"
python3 -B lifetime.py "$OUT/lifetime"
python3 -B slots.py "$OUT/slots"
python3 -B sample_cpu.py "$OUT/cpu"
python3 -B sample_cpu.py "$OUT/skew_cpu" --geometry
```

`rerun.py` 读取每个实验的 plan.json，在临时目录还原源码、运行契约和输入校验、轮换版本顺序并比较原始输入摘要。CPU 型号、频率、负载和调度都会改变绝对值。请按同一次执行里的配对结果比较。只看源码可以运行下列命令。

```sh
D="$OUT/src" python3 -B rebuild.py --sources release8 accepted geometry8 geometryAccepted
```

| 目录 | 研究问题 |
|---|---|
| sustained、accept、clean127、concurrent | 同一接口的长窗口、短窗口、Go 1.27.5 短窗口复测和两个工作协程 |
| controls/slots | 调用方按当前报文长度给每种类型保留最多六个不同的目标。每协程每类型仍只使用一个解码器。独立测量保留内存。支持 --smoke |
| controls/lifetime | 使用 lifetime.py。一个版本只编译一次。通过同一二进制的不同文件名切换目标寿命或解码器数量。每种方式先逐条检查解码、读改写、指针身份和解码器个数。支持 --smoke |
| horizon、horizon127、controls/replicas | 分别使用 horizon.py 交错长短窗口、replicas.py 每个二进制启动两份独立进程。支持 --smoke |
| cpu | 使用 sample_cpu.py 对预热后的独立进程采样，用 gzip -cd 查看 .top.gz 和 .cum.gz 表 |
| samecalls | PR #6、PR #8 和候选在共同支持的负载上比较 |
| mixed、steady | 混合使用普通解码和复用解码的短窗口与长窗口配对 |
| stress、larger、geometry | 服务类型和突发、16 倍工作集、等字节调整嵌套形状 |
| write、exchange、buffers | 复用容量足够的输出、一次请求响应的单端编解码、零容量和 1 KiB 缓冲 |
| stock、stock-key、stock-shape | 三种标准 Go 编码路径与当前候选，改变键长和行分布 |
| arena | 字节缓冲收缩原型在普通输入上的开销。128 KiB 突发的专项另见 raw/arena-spikes |
| attached、attached-shape、nil-hints、cap-hints | 额外的候选路径和预估容量实验，独立于主补丁 |
| delivery、delivery127、dualDelivery、policy、append | 发现存储留存问题之前的 c807b20 对照，仅用于分析历史 |
| grouped、group127、joined | 显式选择的只读 Go 工具链实验。需要 `--allow-probe`，详见 [opt-in](opt-in/README.md) |

`clean127`、`group127` 等带 g127 版本的复测要求 PATH 中的 go 为 1.27.5。历史对照若包含 PR #6，会先在隔离进程中复现该版的 ShortI32 失败，再只测能完成的工作量。未通过差分校验的原型仅用于对比。

### 验证长尾和相邻顺序

在新的输出目录运行。下面的命令从快照构建 PR #8、68a9f0e 与 ea0bc37，并验证同一组命名测试文件。每个实验独占指定的一个可用逻辑核，串行计时。

```sh
CPU=$(python3 -c 'import os;print(min(os.sched_getaffinity(0)))')
python3 -B holdout.py "$OUT/pilot" --cpu "$CPU" --set smoke
python3 -B holdout.py "$OUT/long" --cpu "$CPU"
python3 -B holdout.py "$OUT/ordinary" --cpu "$CPU" --set ordinary
python3 -B guard_parts.py "$OUT/parts" --cpu "$CPU"
python3 -B account.py "$OUT/counts" --guard
```

更换 PATH 中的 go 即可在另一个编译器上复测，使用新目录。中断时重复原来的 holdout.py 或 guard_parts.py 命令并添加 `--resume`。程序先核对配置与源码，再跳过已完成的整批，逐批重测未完成的工作。原始 .interrupted 文件未计入结果。holdout 的长窗口选择 28 种配方、4 个新种子和 6 种进程顺序。每批 1,600 条。复用与复用读改写用系数 12，普通路径用系数 8。

`guard_parts.py` 只在两个候选之间交换 dec_runtime.go，核对其他文件不变，得到四种组合。主效应按每轮两个条件倍率的几何平均数计算，再取各轮中位数。原始表保留每一对直接比较。`account.py` 单独插入回收计数器，计数不参与任何计时。`confirm.py` 只用于核对归档中的两个标准编译器和普通路径三套完整记录。

### 未知字段与行数提示

`python3 -B signal_rows.py "$OUT/signal" --cpu "$CPU"` 对比 PR #8、两次行复用提交与试验性行数提示。可用 `--smoke` 在新目录检查两项配方。正式测试先用 checkptr 比对连续输入和截断输入，再计时。每类嵌套消息隔一条在 STOP 前追加字段 32761，类型 STRING，长度 16,384 字节。不同输入组分别校验原有字节、生成摘要、字段数和改写后总长度。试验代码只应用到临时目录。中断可加 `--resume` 继续。

`python3 -B row_demand.py "$OUT/demand" --cpu "$CPU"` 把一个 7 字节未知字段从消息末尾移至开头。原字段和隔条出现的大块填充保持原样。每条消息逐字节核对，合计 16 组配对。比较 ea0bc37、探测首字段、按本次输入长度限量和按解码器实际读到的容器计数限量。后者只在单字段合格根类型内暂存一个旧指针，缺失或出错时随本次调用结束清除。可用 `--smoke` 检查配置和关键路径，也可用 `--resume` 续跑。完整试验先比对连续流与输入边界。策略代码在 row_demand.py、cases/row_demand.go.txt 和 rightsize.py 中。

另用 `python3 -B size_challenge.py "$OUT/challenge" --cpu "$CPU"` 运行每条恰好 64 KiB 的长尾输入、已知字符串大小交替的输入和内层表为空的输入。每批 320 条，支持 `--smoke` 与 `--resume`。`python3 -B demand_account.py "$OUT/demand-account"` 在同一批种子上用独立程序统计上一个字段顺序实验的原始插入和剩余数量。摘要与随包实测的同名配方核对。

`python3 -B static_write.py "$OUT/static" --cpu "$CPU"` 让 Go 测试导出仓库样本的字段信息，在临时目录中生成量长和编码代码。另在新目录加 `--append` 对比直接追加，两个程序都支持 `--smoke` 和 `--resume`。类型信息来自 defs.ResolveFields。仅支持不含循环、非零默认值、集合、二进制字段和特定字段选项的部分结构体。单个结构体超过 32 个 Go 字段时保留原路径。测试代码通过内部回调接入，公开接口和基准循环一致，写入器不为空时使用原编码器。短缓冲触发回退前可能已有前缀写入，并可能额外分配。只把这一项作为独立的生成代码对照。专项测试核对短缓冲返回错误并且不越界，未要求错误时缓冲区内的内容相同。

`python3 -B field_checks.py "$OUT/field-cli" --cpu "$CPU" --pair 1,2` 先打包精简模拟器，再从隔离目录运行。将 Plus20 的四种输入与 signal 和 demand 的实测首批摘要逐一匹配。另测奇数条数、两协程、字段演进和断点续跑。逻辑核对可替换为实际可用编号。这些记录是功能检查，不计入吞吐汇总。

`python3 -B item_batch.py "$OUT/items" --cpu "$CPU"` 比较 ea0bc37 与三个临时原型。先检查边界和不完整的结果，再计时。安装了 Go 依赖后可加 `--smoke` 或在中断后加 `--resume`。读取计划只处理至少包含一个字符串列表和一个字符串表的扁平结构体。限定 12 个字段、32 个字符串、每个容器最多 8 项、总共 1,536 字节。超出限制的消息由原来的解码器读取，计入结果。生成脚本为 item_batch.py，原型源码在 cases/item_plan.go.txt。

`python3 -B item_cap.py "$OUT/itemcap" --cpu "$CPU"` 用同样的四行结构体差分样本，把首批改成 24 行。三个原型都清空未能回收的旧列表元素，分别尝试照常遍历内部容器、只访问前 N 个非空元素和借够表与切片后停止。N 来自本次可识别的列表头。另用 `extra/list_collision_test.go` 把同一分配里的九个地址映射到同一去重桶，前八个位置占满后观察末尾那个元素是否仍持有旧值。包含未知字段、重复指针和超过 512 个元素的场景。这组测试看可达的引用。

### 隔离连续数组里的旧引用

`python3 -B list_cleanup.py "$OUT/cleanup" --cpu "$CPU"` 用另一份独立补丁 `list-cleanup.patch`，只处理叶子中的字符串列表或字符串表。没有改变回收数量或根据消息预测。脚本分别在第一步、按包长和按行数版上应用、撤回和重新应用，核对恢复的代码。每种版本都用实际解码出的 1,600 个对象写入一段新的 2 MiB 标题，再连续解两行消息。核对存活堆和可达引用，另外对前两个版本做四个种子的配对计时。可在另一个新目录用 `--smoke`，原目录意外中断后用 `--resume`。此补丁放在最终选中的评审版本之后，撤回时首先反向应用 `git apply -R list-cleanup.patch`。

使用 `python3 -B linear_items.py "$OUT/linear" --cpu "$CPU"` 可以在同一套差分测试下检查展开字段循环的原型。它按七个字段的类型顺序生成访问代码。字段 ID、偏移与可选性由每种 Go 类型单独提供。另测非连续的字段 ID、改变后的内存偏移、16 种字段组合、极小的初始缓冲，以及修改输入和解码结果中数字指针后的字符串所有权。只在临时目录生成，不修改 Tero 源树。

### 将重复的量长与写入分派移出循环

运行 `python3 -B flat_write.py "$OUT/flat" --cpu "$CPU"`。可先在另一个输出目录用 `--smoke` 走通流程，原目录中断后加 `--resume`。三种原型都从 PR #8 生成。flatSize 只改 i32、i64 或字符串键对应的结构体指针列表的量长。flatCalls 和 flatLoop 还对 i32 键的列表试验两种写法，一个直接调用已生成的叶子程序，一个在 Go 循环里按实际偏移写出 64 位值、字符串和 64 位值。沿用解析出的字段编号。保留不匹配的结构、短缓冲和自定义写入器的原有路径。先由 checkptr 构建检查完整输出、错误与已写前缀。命中统计使用另一个带计数器的构建，不计入吞吐。

复测使用 `python3 -B row_payload.py "$OUT/payload" --cpu "$CPU"`。四个构建包括 PR #8、flatCalls 和两个共用列表处理函数的版本。使用新种子，不改变公开调用。对照普通字符串和二进制值的完整输出、直接写入回调、截断错误与已经写入的前缀。共用代码只在已经缓存的叶子程序只有一个变长字段时启用。可换目录加 `--smoke`，或在原目录加 `--resume`。

### 一个输入，四种接收端

```sh
python3 -B schema_effect.py "$OUT/schema" --cpu "$CPU"
```

使用 6 组配方和 4 个种子。每个种子核对 4 批各 800 条的输入哈希、字段构成、已知输出长度和编辑后长度。四种接收端的预期差异见[模拟器说明](SIMULATOR.md)。可加 `--smoke` 做短检查或在中断后加 `--resume`。checkptr 测试先行检查类型、缺省值、必填字段、截断与连续输入。实验里的 scalarRows 放宽了一处限制，允许除单个容器外还有直接的整数、枚举、浮点数、布尔值和字符串字段。保留对 InitDefault、其他容器和别名的限制。三个对照依次为 PR #8、ea0bc37、f85b805。

同样的 24 个配方另取 4 个种子，用 `python3 -B root_hint.py "$OUT/roothint" --cpu "$CPU"`，也可以使用 `--smoke` 与 `--resume`。对照三个版本保持不变，第四版在 ea0bc37 上只用字段号匹配的、有界的预读结果限制旧行访问，默认值和完整校验都仍由原解码器处理。分别核对相同字节、提示边界、连续解码与错误状态。原型使用 `cases/root_hint.go.txt` 与 `extra/root_hint_test.go`，无须改动原检出目录。

### 容量提示会不会省掉整次重写

以 PR #8 为基线，在相同批次上把两次调用（量长和写入）、原始追加及改动容量提示后的追加直接比较。三种起始容量各跑一轮。复核时取每批六种版本顺序的中位数，再按 12 个独立种子汇总。使用 9 种配方，三轮核对 108 批输入相同。

```sh
for mode in empty fixed hot
do
  python3 -B capacity.py "$OUT/capacity-$mode" --mode "$mode" --cpu "$CPU"
done
python3 -B -c 'import capacity,sys,pathlib;print(capacity.match(pathlib.Path(sys.argv[1])))' "$OUT"
```

每组可在新目录先试 `--smoke`，中断后可用 `--resume`。empty 每次从空缓冲开始，fixed 轮换八个容量恒为 1 KiB 的槽位，hot 使用足够大的可复用缓冲。前两种均保留最近八条输出，临时扩容只属于当次消息。三组都检查尾部哨兵、输出长度和回读内容。

原型的元数据来自 Tero 的字段解析器。首个直接切片或表的长度决定容量提示的位置。每类最多存 16 个 32 位数字。追加空前缀时使用分组提示，预计可用空间不足一半时会先精确量长。写入逻辑保持原有边界检查，容量不足仍能重试。非空前缀沿用原来的提示。原型的计时不包括插桩，提示可能改变返回切片的容量和分配次数。见 [实现](cases/append_width.go.txt)、[构建](capacity.py) 与 [独立边界测试](extra/append_width_test.go)。

为检查深层单元素列表掩盖了多少大小变化，取八个新种子做第二个实验。三组分别使用 `wrapper_width.py` 和 `--mode empty`、`--mode fixed`、`--mode hot`。不同版本都使用原有追加接口。遇到二进制内容或非列表类型时停止，避免把字节视为列表头。先检查[十层包装、缺省容器和集合校验](extra/deep_width_test.go)。按种子给出区间时，八个样本取最小值和最大值。

```sh
for mode in empty fixed hot
do
  python3 -B wrapper_width.py "$OUT/deep-$mode" --mode "$mode" --cpu "$CPU"
done
python3 -B -c 'import wrapper_width,sys,pathlib;print(wrapper_width.match(pathlib.Path(sys.argv[1])))' "$OUT"
```

### 编码补丁的独立复核

从 PR #8 的 64e56ed 起用 `git apply --index append-width.patch`。追加实验可再用 `git apply --index append-wrappers.patch`。另一份 `list-payload.patch` 单独作用于量长和写入。用 `python3 -B encoder_review.py "$REPO"` 对照三组计时源文件并验证正反应用。脚本也检查它们与 review-ready 和两条解码候选的应用顺序。即使补丁可以组合，也不能将各自倍率相乘。

在对应 Go 工具链下加 `--test "$OUT/encoder-matrix"` 复测。三个工具链都分别比较 PR #8、独立编码补丁和叠加 review-ready 后的结果。比较完整输出、短缓冲的部分写入、错误、直接写入回调，组合后再做 Apache 解码验证。Go 1.26.12 还运行 vet 和 arm64 模拟测试，可用 QEMU 指定 qemu-aarch64。JIT 版本用 checkptr 和并发测试，race 构建不会运行这些 JIT 路径。

用 `python3 -B encoder_checks.py "$OUT/encoder-cli" --cpu "$CPU"` 从重新打包的独立模拟器验证 width、deep 和 payload。三者在相同的输入和所有权策略下单独与 PR #8 对比，另检查中断恢复和错误参数。

### 只在零容量追加时预测长度

`empty-append.patch` 和 `empty-append.bundle` 以 64e56ed 为起点，包含相同的 539c985 改动。它与先前的 width、deep 是独立备选，不能重复应用。评审修复、两组解码改动、附加编码改动有单独的应用与回退检查。核对程序只从指定仓库读取已有对象，在临时目录解包。

```sh
python3 -B empty_review.py "$REPO" --full
python3 -B review_builds.py "$REPO"
python3 -B encoder_checks.py "$OUT/review-cli" --review --cpu "$CPU"
for mode in empty fixed hot
do
  python3 -B cold_append.py "$OUT/cold-$mode" --mode "$mode" --cpu "$CPU"
done
python3 -B -c 'import cold_append,sys,pathlib;print(cold_append.match(pathlib.Path(sys.argv[1])))' "$OUT"
python3 -B append_account.py "$OUT/attempts" --official "$OUT/cold-empty"
```

`empty_review.py` 可加 `--test "$OUT/empty-matrix"`。该检查需要在 Go 1.20.14、1.26.12 和 1.27.5 下各执行一次。Go 1.26.12 的 arm64 检查会调用 `QEMU`，默认 qemu-aarch64。`cold_append.py` 复测 12 个种子，配方各 1,600 条。`append_account.py` 只在临时诊断程序里加两个计数点，分别记录首次写入的容量和容量不足的分支。先完成全部回读和一轮预热，再对每批计数一次。逐批核对摘要、消息类型分布和输出总长度。正式计时的代码不含这两个计数点。

从空缓冲开始不代表进程从未执行过编码。`append_account.py` 在每个实现各自的单个进程中连续更换配方。下面的 `fresh_append.py` 为每个版本、配方和种子都另起进程，程序内仍先预热一遍，统计第二遍。用 `--order` 时只统计编码，不重复执行已在正式计时前覆盖的全部逐条校验，必须用摘要与正式记录核对。

```sh
python3 -B fresh_append.py "$OUT/independent" --cpu "$CPU" --official "$OUT/cold-empty"
python3 -B arrival.py "$OUT/arrival" --cpu "$CPU"
python3 -B fresh_append.py "$OUT/arrival-counts" --cpu "$CPU" --order --official "$OUT/arrival"
bash arrival_cli.sh "$CPU" "$OUT/arrival-cli"
```

`arrival.py` 使用另 12 个输入种子，比较 10% 和全量嵌套两种比例、2 至 106 与 2 至 320 两档行数。每组使用相同的一批对象，在同一服务、同一嵌套类型的消息所在位置之间做三种排列。统计消息原始编码长度的变大和变小次数，计入从批尾回到下一批的第一个同类请求。核对原序、其余消息的内容与位置、嵌套消息的多重集摘要，以及整批所有输入、输出和读改写字节数。只有同类型消息移动，未知字段与消息一同移动。

### 两个协程共享编码程序

在同一进程运行两个工作协程。分别生成 1,600 条输入，用原种子及加 104,729 后的种子。每个协程拥有独立的读写目标与输出缓冲。编码时相同类型共享 Go 进程内的容量记录。运行前核对真实回读结果，执行时边界和写入长度检查保留。设 GOMAXPROCS 为 2，进程可在两个指定逻辑 CPU 上调度。同一时间只测一个版本。该实验比较同等并发下的补丁效果，不能直接据此推断增加 CPU 的收益。

Service0、Service10 和 Service20Wide 的网关、列表、批处理、额外嵌套比例分别为 60/30/10/0、51/28/11/10 和 48/24/8/20。额外嵌套按 50/30/20 分成短列表、分组表和十层列表。TenRPCWide 全部为十层列表。每批按八条一组生成，10% 进行字段演进。嵌套消息都加入序号、标签、默认值初始化和 Base，然后在各服务下的同类消息间打乱。Wide 两组采用 2 至 320 行，其余含嵌套的组为 2 至 106 行。

```sh
GO126=/path/to/go1.26.12/bin
GO127=/path/to/go1.27.5/bin
for job in go126-empty go127-hot go126-hot go127-empty
do
  tool=${job%-*}
  mode=${job#*-}
  bin=$GO126
  if [ "$tool" = go127 ]; then bin=$GO127; fi
  PATH="$bin:$PATH" python3 -B shared_append.py "$OUT/shared/$job" \
      --cpu 1,2 --tool "$tool" --mode "$mode"
done
python3 -B -c 'import shared_append,sys,pathlib;print(shared_append.match(pathlib.Path(sys.argv[1])))' "$OUT/shared"
```

程序对比 PR #8、单独 539c985 和包含 review-ready、performance-guarded、empty-append 的组合。四种配置有相同的 96 条协程输入序列，每一条对应一个配方和种子。短测请另选目录并加 `--smoke`。若在 1、2 号逻辑核以外运行，所有配置都要用相同的 CPU 列表。

### 输入忽大忽小时容量提示的成本

在 PR #8 上直接应用 `append-adaptive.patch`，或者在 539c985 上追加 `append-decay.patch`。这两种方式的 Git 树相同。`append-decay.bundle` 依赖 `empty-append.bundle`。用 `decay_check.py` 验证两种方式、回退、与两条解码候选叠加的顺序，以及实际计时用的源码。`--test "$OUT/decay-matrix"` 可以重跑对应编译器上的测试。

```sh
python3 -B decay_check.py "$REPO" --full
for mode in empty hot
do
  python3 -B decay_study.py "$OUT/decay-$mode" --mode "$mode" --cpu "$CPU"
done
python3 -B -c 'import decay_study,sys,pathlib;print(decay_study.match(pathlib.Path(sys.argv[1])))' "$OUT"
python3 -B fresh_append.py "$OUT/fresh-decay" --decay --official "$OUT/decay-empty" --cpu "$CPU"
```

八个新种子，每个种子十二组负载，三种实现，六种进程顺序。前六组全部使用十层列表和固定 32 行，128 个叶子字符串各长 12 B 或 28 B。两组消息的编码分别占 3,537 B 和 5,585 B。AfterSpike 是一条大消息后跟 1,599 条小消息。Plateau1、4、8、32、800 都有 800 条大消息和 800 条小消息，按指定长度组成大小交替的段。按大小拆开并保留各自顺序后计算 SHA-256，验证五种相邻关系使用相同的消息。另核对重排后完整输入的五个摘要各不相同。

计数器用独立程序，每一批都以新进程启动，预热一整批后观察下一批。每次重试都核对第一次的容量、完整消息长度及实际返回切片。程序同时核实可预期的边界。例如连续八次小消息后刚好下调估计，下一条大消息会触发一次重写。对于大小各八条交替的 1,600 条输入，预期重写 100 次。计时程序不含这些计数器。也可在小包内用 `--candidate adaptive --writer both --buffer 0` 与 PR #8 对照。

### 仓库原版 BenchmarkArchetypes

同一核、单协程，直接编译原有的三个测试文件，先校验 15 个样本、实际后端及 Apache 回读，再在独立进程中计时。六个版本各用不同的库实现，搭配相同的原始基准源码。每组六轮用 Williams 设计平衡位置与相邻顺序，共两组。保留每次运行的原始 Go 输出，可用常规 Go 工具读取。

```sh
GO126=/path/to/go1.26.12/bin
GO127=/path/to/go1.27.5/bin
PATH="$GO126:$PATH" python3 -B archetypes.py "$REPO" "$OUT/fixtures-smoke" --smoke --cpu "$CPU"
PATH="$GO126:$PATH" python3 -B archetypes.py "$REPO" "$OUT/archetypes/go126" --cpu "$CPU"
PATH="$GO127:$PATH" python3 -B archetypes.py "$REPO" "$OUT/archetypes/go127" --cpu "$CPU"
python3 -B archetypes.py "$REPO" "$OUT/archetypes" --verify-both
```

完整运行可用相同参数加 `--resume` 续跑。仅校验已经落盘的完整进程结果。每轮每个实现的样本顺序由仓库基准决定。固定的样本重复运行 12 轮，不能视作抽到了 12 种不同的服务负载。原版 AppendObject 在计时前准备好空间。它适合检查已有缓冲的回退，空缓冲表现用上一节的对照。

### 12 个新种子复核

使用三份不变的库代码。每种配方使用 12 个种子，每个种子把 3 种实现的全部 6 个顺序各测一遍。独立记录 5 种操作的吞吐、CPU 时间、分配量、自动 GC 和逐条延迟。两个编译器在相同的逻辑核和环境中依次运行，编译和计时互斥。复核脚本校验库文件与前期实验完全相同，校验两个编译器之间的批次、输入摘要和统计信息。正式运行校验版本为 Linux amd64 的 Go 1.26.12 和 Go 1.27.5。

```sh
# 在完整实验目录中执行。下列两个路径分别指向对应发行版的 bin 目录。
GO126=/path/to/go1.26.12/bin
GO127=/path/to/go1.27.5/bin
export GOTOOLCHAIN=local
PATH="$GO126:$PATH" python3 -B replication.py "$OUT/pilot12" --smoke --cpu "$CPU"
PATH="$GO126:$PATH" python3 -B replication.py "$OUT/replication/go126" --cpu "$CPU"
PATH="$GO127:$PATH" python3 -B replication.py "$OUT/replication/go127" --cpu "$CPU"
python3 -B -c 'import replication,sys;from pathlib import Path;print(replication.same_inputs(Path(sys.argv[1])))' "$OUT/replication"
```

最终应输出 120。中断后，用原命令加 `--resume`。若已有 gains.csv，仅重新生成种子级表则加 `--check-only`。by-seed.csv 保留每一批的中位数，seed-summary.csv 再等权汇总 12 批，其他表使用所有 72 个窗口。三种实现按 PR #8、按包长 ea0bc37、按行数 f85b805 的次序列出。以每个新种子为单位取中位数，可以减少重复同一批输入对区间的影响。

### 复用目标与列表长度

`python3 -B slots.py "$OUT/slots" --cpu "$CPU"` 在 PR #8 和原行复用方案上对比每类型单目标与按长度分档。每种实现只编一份二进制。`python3 -B listbands.py "$OUT/listbands" --cpu "$CPU"` 用 ea0bc37 的同一二进制对比四种目标安排。只给 ArchListOfPtrStructs 分两档时，以收到的字节数是否达到 4 KiB 选择目标，另外两种策略为每个类型分两档或六档。两个测试均按类型共用解码器，任何结果都在下一次解码前使用完。生成器将名义长度 8 和 64 分别在 6 至 10 以及 48 至 80 间扰动。列表切换数按类别统计，每帧另检验实际长度是否落入所属范围。内存列用单独的堆测量程序收集。

### 按列表计数选择第二个目标

`python3 -B route.py "$OUT/route" --cpu "$CPU"` 比较同一个可执行文件的四种调用策略。先跑 `--smoke` 时请另选新目录。用 `python3 -B route.py "$OUT/routejoin" --cpu "$CPU" --join` 以 PR #8 和 ea0bc37 分别测试单目标和按列表行数选择双目标。都支持 `--resume` 和 `--check-only`。若发生中断，保留原批次的二进制摘要并核对新编译的源码，程序只重跑未完成的批次。

计时程序在每次调用中读取当前消息。只为 ArchListOfPtrStructs 的字段 1 选择目标，其余类型不变。最多检查 12 个字段头或结束符。测试先核对一部分批次中的目标、解码器、已修改的对象与输入摘要。保留堆按 12 套预热后的独立状态取平均，每个版本比较 3 个种子。Pad 与 Front 将该类型的消息逐条补到 16 KiB，核对移动字段后其余字节不变。所有正式批次都先独立验证完整解码、字段修改和重新编码。代码见 [目标选择](cases/list_target_test.go.txt) 和 [对照](extra/route_test.go)。选错目标的代价仅影响性能和内存，提示不参与解码器的校验或分配。

### 单独控制长短列表的切换频率

`python3 -B list_order.py "$OUT/listorder" --cpu "$CPU"` 先生成和演进消息。只从原序列中取出结构体列表，保留长列表与短列表各自的顺序，分成等轮数，按短、长交替的组放回原有位置。原顺序也保留一组。两组配方各用八个种子，四种顺序。对单目标和按计数分流的两个目标使用同一个可执行文件。每种子六轮，其中各有三轮先测单目标和先测双目标。可先换用新目录加 `--smoke`，正式测量中断后加 `--resume`。

用 `python3 -B series_checks.py "$OUT/list-cli" --cpu "$CPU" --pair 1,2` 在临时目录生成独立模拟器压缩包后验证相同的四种顺序。检查短列表不足、无列表、两协程混合复用、字段演进、不同接收端、输出缓冲和恢复中断。会用 `raw/controls/listorder/order.log` 核对已实测的输入。可将逻辑核换成本机可用的编号。

## 3. 在已有 Git 仓库中评审

### 基准与五项修复

`review-ready.patch` 包含 `review-first.patch` 和 `list-cleanup.patch` 的累计改动。若只看库修复，用 `safety.patch` 再加 `list-cleanup.patch`。以下验证在临时目录中建立独立的 Git 工作树，REPO 指向含 PR #8 历史的本地仓库。

```sh
REPO=/path/to/tero
BASE=64e56ed263431dbca9890ab63ac633bf843f7ed8
CHECK=$(mktemp -d)
git -C "$REPO" worktree add --detach "$CHECK/ready" "$BASE"
git -C "$CHECK/ready" apply --index --whitespace=error "$LAB/review-ready.patch"
git -C "$CHECK/ready" write-tree
python3 -B verify_cleanup.py "$REPO"
bash safety.sh "$CHECK/ready" "$CHECK/ready-log"
```

预期 Git 树为 `960a3d270d9b3bde2d67bbe11245921fe232bbf1`。需要独立验证修复前失败的情况，用 `python3 -B ready_check.py "$REPO" "$OUT/ready-matrix"`。先在各次调用前选择对应的 Go 工具链。Go 1.26.12 需要可用的 qemu-aarch64，可设 QEMU 指向可执行文件。旧版本预期检查到被拒绝的元素仍保留旧引用。新版本检查根模块、tests 模块、checkptr 和两种后端的 Apache 互通。

如已载入 `tero.bundle`，可另用 `git -C "$REPO" fetch "$LAB/list-cleanup.bundle" refs/heads/fix/tero-list-retention:refs/remotes/tero-lab/fix/tero-list-retention` 读取相对 23e4567 的单独提交 fdafb73。这个提交使用父提交原有的测试目录。累计补丁包含最新变长行基准，库实现与该提交一致。

### 历史四项修复及性能对照

以下步骤使用一个独立工作树，REPO 指向含 PR #8 历史的本地仓库。完整树等于 `test/tero-variable-rows` 的 68a9f0e，编解码实现等于 `perf/tero-eager-rows` 的 b74890f。

```sh
REPO=/path/to/tero
BASE=64e56ed263431dbca9890ab63ac633bf843f7ed8
WORK=$(mktemp -d)
git -C "$REPO" worktree add --detach "$WORK/check" "$BASE"
git -C "$WORK/check" apply --check "$LAB/complete.patch"
git -C "$WORK/check" apply "$LAB/complete.patch"
git -C "$WORK/check" diff --check
bash validate.sh "$WORK/check" "$WORK/log" jit
```

上面的 complete.patch 也可以分两个阶段评审。另开一棵干净工作树，下列命令从 PR #8 依次应用基准与四项修复、其余性能优化。最后一条撤回第二阶段，保留第一阶段。

```sh
git -C "$REPO" worktree add --detach "$WORK/staged" "$BASE"
git -C "$WORK/staged" apply "$LAB/review-first.patch"
git -C "$WORK/staged" apply "$LAB/performance-after.patch"
git -C "$WORK/staged" apply -R "$LAB/performance-after.patch"
python3 -B stages.py "$REPO" "$OUT/stages" --smoke
```

stages.py 使用独立临时目录，分别从同一原始提交还原纯基准、第一阶段和完整候选。去掉 --smoke 并更换输出目录即可复测。其余选择均从同一 BASE 起步，避免重复叠加累计补丁。

- 只评审四项修复，使用 `safety.patch`。该补丁不含混合基准，验证命令为 `bash safety.sh "$WORK/check" "$WORK/safety-log"`。
- 需要所有库改动和内部回归测试，使用 `eager-code.patch`。需要常规基准和 Apache 互通测试，使用 `eager.patch`。可在后者上再加 `geometry.patch` 得到完整版本。
- 只需要模拟负载和互通测试，直接应用 `synthetic-only.patch` 即可。也可在 PR #8 上按顺序应用 `patches/00-workload.patch`、`next/07-apache-interop.patch`、`next/08-reuse-edit.patch` 和 `16-geometry.patch`。用 `git am` 读取邮件形式的补丁。这个组合保留 PR #8 的库代码。
- 逐项评审完整版本时，在全新工作树执行 `git am "$LAB"/patches/*.patch "$LAB"/next/*.patch "$LAB"/16-geometry.patch`。保留原提交 ID 可以用 `git bundle verify "$LAB/tero.bundle"` 检查前置提交，再用 `git fetch "$LAB/tero.bundle" refs/heads/test/tero-variable-rows` 取回目标提交。
- 在实验目录运行 `python3 -B verify_delivery.py "$REPO"`，会在临时副本中核对补丁、分步提交和 bundle 的文件树。用 `python3 -B verify_sources.py "$REPO"` 可解出全部计时工程，核对源码哈希并对照 Git 文件。需要足够的临时空间。
- 若要在空目录重做独立补丁验证，运行 `R="$REPO" bash release_checks.sh "$OUT/release"`。该脚本还会复核带有明确 --allow-probe 参数的两个隔离工具链实验。仅使用标准 Go 的机器可跳过该脚本，按上一项和下方 Go 命令单独验证。

### 按输入长度控制行复用的版本

从 PR #8 评审 ea0bc37 时，把上面的 complete.patch 换成 `guarded.patch`。分步评审保留 `review-first.patch`，把第二步替换为 `performance-guarded.patch`。如果已经应用到 68a9f0e，只需再应用 `row-guard.patch`。三种路径得到相同文件树。下面用两个 bundle 保留原提交，第二个依赖第一个中的 68a9f0e。

```sh
git -C "$REPO" fetch --no-tags "$LAB/tero.bundle" refs/heads/test/tero-variable-rows
git -C "$REPO" bundle verify "$LAB/row-guard.bundle"
git -C "$REPO" fetch --no-tags "$LAB/row-guard.bundle" refs/heads/perf/tero-row-guard
git -C "$REPO" worktree add --detach "$WORK/guard" ea0bc37
python3 -B verify_guard.py "$REPO" --full
```

`verify_guard.py` 仅在临时 Git 仓库中核对两种分步应用与撤回、完整补丁、提交、库文件和计时源码。若只想检查归档，可跳过 fetch 和 worktree 两步，直接将含 PR #8 历史的仓库传给它。执行 `validate.sh` 时把上述 `$WORK/check` 改为 `$WORK/guard` 即可测试新方案。单独复查后缀长度时，先准备三份不同路径名的源码，然后使用 `python3 -B boundary.py "$OUT/boundary" PATH_TO_PR8 PATH_TO_OLD PATH_TO_GUARD`。

### 按容器行数限制回收的独立版本

`perf/tero-row-count` 的 f85b805 与 ea0bc37 拥有相同的父提交 68a9f0e。分步评审先应用 review-first.patch，第二步只用 performance-counted.patch。已经在 68a9f0e 时可只用 row-count.patch。两种路线最后的文件树应该相同。在 ea0bc37 上需先撤回对应的性能补丁，避免叠加两种回收方式。下面的命令基于本地 Git 历史，使用独立工作树。

```sh
git -C "$REPO" fetch --no-tags "$LAB/tero.bundle" refs/heads/test/tero-variable-rows
git -C "$REPO" bundle verify "$LAB/row-count.bundle"
git -C "$REPO" fetch --no-tags "$LAB/row-count.bundle" refs/heads/perf/tero-row-count
git -C "$REPO" worktree add --detach "$WORK/count" f85b805
python3 -B verify_count.py "$REPO"
```

verify_count.py 在临时仓库载入两个 bundle，核对两条补丁路线与逆向撤回结果。只用它验证归档时不必手动执行 git fetch。库文件摘要应与 demand、challenge、replication 中的 countRows 完全相同。两个候选涉及的公开接口文件均保持不变。

## 4. 直接跑 Go 基准和兼容性检查

具名文件可以避开 tests 模块其他测试文件初始化时启动的连续强制 GC。这里仍保留正常自动 GC。后端探针检查进程中首次编译，重复运行需要新建测试进程。Go benchmark 的一次迭代包含一整批消息，优先读 ns/msg、messages/s 或 ns/rpc。

```sh
(
  cd "$WORK/check/tests"
  export FRUGAL_NO_JIT=0 FRUGAL_CONTRACT_BACKEND=jit GOMAXPROCS=1
  export TERO_MIX_PROFILES=Fleet,Plus5,Plus20 TERO_MIX_SEED=7301
  for run in 1 2 3
  do
    go test -mod=readonly -count=1 -run '^TestAPIContract_Backend$' \
      -bench '^BenchmarkSynthetic(Mix|RPC)$' -benchmem -benchtime=500ms \
      archetypes_test.go api_contract_test.go synthetic_*test.go
  done
)
python3 -B matrix.py "$WORK/check" "$WORK/matrix" go:vet,reflect,jit,race
```

`jit` 对根模块和 tests 模块启用 checkptr=2，并运行编解码器专项测试。`race` 使用仓库在竞态检测下选择的反射后端。可选 arm64 和 arm64-probe 需要 QEMU 环境变量指向 qemu-aarch64。模拟执行和交叉编译只能检验可用性。

## 5. 审核原始记录

```sh
sha256sum -c SHA256SUMS
python3 -B audit.py
python3 -B check_cli.py example
node check-report.js
node check-recipe.js example
```

每份完整 JSONL 或 JSONL.GZ 的首行包含输入摘要与服务、类型分布，后续各行记录计时窗口和独立延迟采样。审计会重算每个对照的 CSV、检查每一对的顺序、处理条数、实际字节量、对象生命周期、构建与兼容性结果。被打断的批次保留为 .interrupted 文件，不参与统计。`raw/stability.csv` 还按种子、版本先后以及每个窗口是否触发自动 GC 分拆结果。环境在 12 月 18 日 04:33 UTC 左右重启过一次。正在运行的兼容性检查分阶段补齐。每个配对计时实验均在同一段运行期内完成，不将两次实验的绝对耗时相除。报告可在副本中通过 `python3 -B report.py` 重新生成，交互逻辑的离线检查需要 Node.js。

原始对照用 TestSyntheticLab 或 TestSyntheticRPCLab 接收计时命令。PR #8 和候选归档中的具名文件只有一个注册差异，后者在 BenchmarkSyntheticMix 中还列出 ReuseEdit。计时命令直接调用同一个工作函数。verify_sources.py 会检查该位置在注册函数内，逐字节核对其余所有参与计时的源码，也记录原始文件摘要。新模拟器、horizon.py 和 replicas.py 在编译前统一注册列表。

实验包内的其他 Python 和 Shell 脚本保留了候选的构造和试验过程。日常验证使用上述入口即可。维护脚本中的临时目录、CPU 编号和 Go 安装路径来自本次机器。
