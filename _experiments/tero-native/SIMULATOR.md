# Tero 合成负载模拟器

仅用相对权重、随机种子和公开样本生成 Thrift Binary 消息。无需服务流量、业务 IDL、日志或配置。工具不读取生产系统，不向外上传结果。它会在临时目录生成两个版本的测试程序，在输出目录写入计时记录和本地报告。

## 先试算一批消息

直接打开 [recipe.html](recipe.html)。选择预设，调整权重、总条数和复用策略。预览按服务和类型两次取整，标出因取整落空的分组。只显示条数，字节量和吞吐量需要实测。页面生成的命令可以先做冒烟检查再正式运行，也可以只生成 JSON。页面没有联网功能，不读取文件。

## 第一次运行

解压后进入 tero-simulator 目录。需要 Linux amd64 或 arm64、Python 3.9 及以上、Go、Git、tar 和 taskset。标准复测使用 Go 1.26.12。Python 只使用标准库。复测无需拉取 Tero 仓库。Go 仍需要项目 go.mod 和 go.sum 中的依赖。若内网已经备好 Go 模块缓存，请设 GOPROXY=off。离线环境可保留下一行以阻止依赖下载。

```sh
export GOPROXY=off
sha256sum -c SHA256SUMS
OUT=$(mktemp -d)
python3 -B simulate.py "$OUT/check" --smoke
python3 -B check_cli.py "$OUT/check"
```

用浏览器直接打开结果目录里的 result.html。冒烟模式只验证构建和数据一致性。正式运行时去掉 --smoke，每次换用一个新目录。命令默认使用当前进程可用的第一个逻辑核。建议在没有其他负载争用该核的机器上复测。

## 复测准备评审的版本

命令里的 `--candidate` 选择与 PR #8 比较的改动。要评估实际组合，直接测下面的选项。单项测试的倍率相乘会漏掉缓冲、对象复用和垃圾回收之间的相互影响。

| 选项 | 基于 PR #8 的改动 | 默认写入 |
|---|---|---|
| ready | 五项存储修复，包括被舍弃的旧行所保留的引用 | sized |
| guarded | ready 加上按输入长度决定是否回收旧行 | sized |
| counted | ready 加上在支持的结构里根据合法容器头的行数回收旧行 | sized |
| empty | 539c985，仅在追加到零容量的缓冲时按容器长度预测 | append |
| combined | guarded 加上 empty | append |

```sh
for choice in ready guarded counted empty combined
do
  python3 -B simulate.py "$OUT/review-$choice" --candidate "$choice" \
    --weights 51,28,11,10 --shapes 50,30,20 --batch 1600 \
    --geometry varied --keys mixed --burst 8 --spread --evolve 10 \
    --reuse 0,50,100 --writer append --buffer 0 --smoke
  python3 -B check_cli.py "$OUT/review-$choice"
done
```

测试工具按文件摘要核对评审补丁，只应用库内的改动，测试工具本身在两侧保持相同。报告列出候选的 Git 树编号。`empty` 和 `combined` 在 `--buffer hot` 或正容量下不会为本次调用选择新提示。可用新目录将 `--buffer 0` 换为 `--buffer 1024` 或 `--buffer hot` 检查原有调用方式。

## 选择与 PR #8 比较的版本

默认 `--candidate rows` 使用原行复用方案 b74890f。它在外层行数稳定时减少分配，但在大消息之后收到小消息时可能花大量时间清理用不上的旧行。`--candidate guard` 选择本地提交 ea0bc37。它遇到输入明显缩短时会跳过旧行，仍然完整解码。还有一版实验候选 `--candidate count` 对应本地提交 f85b805。它只在符合条件的单字段根结构上，读到合法的容器头之后才按实际行数限制旧行回收。回收和解码都在返回前完成。字段位置和额外字节会影响按包长作出的判断。固定宽度的短结构体列表也可能因新增检查变慢，建议分别测试。

三个候选均与 PR #8 比较。原行复用与按包长控制的同轮对照保存在完整实验包 raw/confirm 目录。按包长和按行数的直接比较见 raw/controls/demand，两个编译器的独立复测见 raw/replication。

```sh
python3 -B simulate.py "$OUT/wide" --candidate guard \
  --weights 48,24,8,20 --batch 1600 --geometry wide \
  --reuse 0,100,OnlyNested --writer sized --scale 12
python3 -B check_cli.py "$OUT/wide"
```

保持其他参数和种子相同，把 `--geometry wide` 改成 `--geometry even`，另选新目录复测。示例中 320 条额外嵌套消息按默认权重分为 192、64、64 条。三组都能分成完整的 16 条块，总输入字节相同。只改 `--burst` 可单独检查相邻消息顺序，启用 `--evolve` 时还会改变哪些消息收到演进字段。

## 单独比较编码

以下候选均从 PR #8 开始，只修改编码。解码器沿用 PR #8，解码吞吐的变化可以帮助判断测量波动。与上面的三个解码候选分开测试。工具在临时目录直接应用随包补丁，验证补丁和完整的实现代码摘要，不依赖本地工作树。

| --candidate | 改动 | 未指定 --writer 时 |
|---|---|---|
| width | 首个容器长度选择容量记录，减少追加时的扩容和重写 | append |
| deep | 在 width 上最多跟随 12 层单元素列表，取首个分叉的长度 | append |
| empty | 只在零容量追加时按首个分叉长度分组，保留其他缓冲上的原逻辑 | append |
| adaptive | 8b9e019，在 empty 上跟踪连续八次用量低于预估容量 7/8 的写入，按近期峰值下调 | append |
| payload | 一行结构体列表共用量长和写入逻辑，使用已有的叶子编码程序 | sized |

```sh
for candidate in width deep empty adaptive payload
do
  python3 -B simulate.py "$OUT/encode-$candidate" --candidate "$candidate" \
    --writer both --buffer 0 --weights 51,28,11,10 --shapes 50,30,20 \
    --geometry varied --keys mixed --spread --burst 8 --evolve 10 \
    --batch 1600 --reuse 0,100 --rounds 6 --scale 8
  python3 -B check_cli.py "$OUT/encode-$candidate"
done
```

容量预测只会影响追加。要看实现变化，请把追加跟追加比。先量长再写的结果也保留作对照。可以换新目录分别用 `--buffer 1024` 和 `--buffer hot`。要专测十层列表，用 `--weights 0,0,0,1 --shapes 0,0,1 --geometry wide`。这些容量提示可能改变返回切片的容量。`adaptive` 会在一段小消息后尝试降低预估值。若下一条马上变大，可能因此遇到空间不足，重新量长并写入。比较 `empty` 和 `adaptive` 时应同时查看分配量和吞吐。payload 依赖 amd64 的叶子程序和具体字段布局。其他结构以及直接写入回调仍走通用路径。

## 同一条消息，接收端认识几个字段

默认 `--schema plain` 使用原有样本。以下四种设置都会为三类额外嵌套消息的每条输入加上完全相同的 125 B，包含一个序号、一个标签和字段号为 255 的 Base。前两个字段在行容器之前或之后交替出现。固定其他参数可让四种接收端读到相同的字节序列。

| 选项 | Go 目标对象 | 每条嵌套消息写回时增加 |
|---|---|---:|
| solo | 只认识行容器，其余跳过 | 0 B |
| scalar | 还认识必填序号和字符串标签 | 28 B |
| init | 字段同上，另有 InitDefault 初始化标签 | 28 B |
| rpc | 在 init 的基础上还读取含有小 Map 的 Base | 125 B |

```sh
for schema in solo scalar init rpc
do
  python3 -B simulate.py "$OUT/view-$schema" --schema "$schema" \
    --candidate count --batch 800 --weights 51,28,11,10 --shapes 50,30,20 \
    --geometry varied --spread --burst 8 --evolve 10 --reuse 0,100 --scale 6
done
```

四种模式保持原来的公开接口和 Thrift Binary 协议。未知字段按接收端原有语义跳过。适合先比较纯解码，再分别看同一目标下的读改写。f85b805 只有在 solo 或原始单字段结构中可能进入按行数限制回收的路径，其他类型仍使用一般复用逻辑。完整实验包的 schema_effect.py 另测了一个允许附加普通标量的原型。

## 输出缓冲够大吗

容量会影响追加写入的结果。默认 `--buffer hot` 为同一工作协程反复使用一个足够大的缓冲。改用 `--buffer 0` 时每条都从空缓冲开始。指定正整数时每个工作协程轮换使用八个固定容量的槽位。两种非默认方式保留最近八次输出，某条消息扩容后下一轮仍使用原来的容量。八个槽位在计时前准备，计时包括每条消息需要的额外分配和重试。配置大缓冲时，要为每种写法、每个实现和每个工作协程分别留空间。

```sh
for capacity in hot 0 1024
do
  python3 -B simulate.py "$OUT/write-$capacity" --buffer "$capacity" --writer both \
    --weights 48,24,8,20 --batch 1600 --reuse 100 --scale 4 \
    --seeds 2767,3881,7043,7979,9181,9907 --rounds 6
done
```

先看每份报告的“同一实现，比较调用”，在同一容量下选择写入方式。不同容量之间没有配对，不能直接相乘。参数只改变基准如何调用现有接口。完整实验包里另外测试了预测容量的编码器原型，精简包里的三个候选沿用原编码器。

## 同一解码器能否少清理大列表

`--targets one` 是默认设置，每个工作协程给每种可复用的 Go 类型准备一个解码器和一个目标对象。短列表与长列表可能交替使用同一个目标。另两种调用方式仅针对 ArchListOfPtrStructs 类型，计时包含目标选择。普通解码不受影响。

- `--targets bytes` 把小于 4 KiB 和其余消息分给两个目标。大字符串或未知字段会使包长和列表长度不再匹配。
- `--targets count` 读取当前 Thrift Binary 消息中字段 1 的列表计数。少于 32 项时使用第一个目标。最多检查 12 个字段头或结束符，支持跳过定长数字、字符串和简单结构。遇到不支持的前缀、无法确认计数等情况时用第一个目标。始终调用完整解码器，它负责实际校验和错误处理。
- 两个目标都由同一个工作协程独占，仍共用原解码器。必须在下次调用或 Reset 前消费结果。需要让结果跨调用存活时选择独立解码。这里的字段号、类型和阈值仅适用于本组样本。

同一次命令中 PR #8 和候选使用相同调用方式。比较不同目标策略时，保留种子和其余参数，另用新目录运行。完整实验包里的 route 和 routejoin 包含同一轮内切换策略的配对实验。

## 改变嵌套消息的先后顺序

`varied` 和 `wide` 先从一个周期内分配行数，再打乱整块。`--burst 8` 可能保留连续变大的消息，容易让按上一条大小准备的输出缓冲失准。要检查顺序对结果的影响，可以把同一批消息在各自服务与类型的位置间重新排列。

```sh
for mode in original reverse shuffle
do
  python3 -B simulate.py "$OUT/arrival-$mode" --candidate combined \
    --weights 51,28,11,10 --shapes 50,30,20 --batch 1600 --keys mixed \
    --burst 8 --geometry varied --evolve 10 --spread --buffer 0 \
    --reuse 0,50,100 --row-order "$mode" --smoke
done
python3 -B row_permutation.py "$OUT/arrival-original" "$OUT/arrival-reverse" "$OUT/arrival-shuffle"
```

三次使用相同种子。`original` 保留生成顺序。`reverse` 在各组内把首尾对调，含批尾接批首的变长与变短次数会互换。`shuffle` 在各组内独立重排。每种方式同时移动该消息的值、输入字节、键和未知字段。工具核对所有嵌套消息的内容摘要，以及其他消息的内容和位置。未设置 `--row-order` 时不做这一步统计。

`row-order.csv` 记录每批次每个工作协程的摘要、变大变小次数和相同长度次数。长度取原始对象编码的字节数。部分复用时，位置对应的复用决策不变，哪些具体消息被复用及其字节占比可能变化。先检查这些数字，再根据业务假设解读完整计时。

## 同样的服务比例，不同的列表顺序

`--burst` 控制所有样本在生成时如何分块打乱。可在字段演进之后用 `--list-run` 单独控制结构体指针列表。短列表长 6 至 10 项，长列表为 48 至 80 项。每种列表各自的顺序都不改变，其他消息的位置和字节也保持原样。选择目标的程序看不到生成配方和预先分类。判断用到的输入检查仍计入耗时。

- 省略参数，沿用原有配方。给出 `--list-run 0` 时保留原顺序，并额外记录列表切换。
- 给出 1 至 20,000 之间的整数，按该长度给长列表分组。设有 320 条长列表，参数为 8，得到 40 组。短列表按相同的组数均分，在每组长列表前放一组短列表。收尾相接计为每批切换 80 次。短列表数量不足时，分组数最多为短列表条数。如果只有一种长度就保持原序。
- 计数按工作协程分开。报告同时显示全量和实际走复用解码的那些列表。后者按复用规则去掉独立解码的消息，实际切换次数可能更少。计数是相邻列表跨过 32 项分界的次数。选择目标时若按包长分流，或列表头不可见，目标切换次数可能不同。

```sh
for run in 0 1 8 64
do
  python3 -B simulate.py "$OUT/order-$run" --weights 0,1,0,0 --candidate guard \
    --batch 1600 --list-run "$run" --targets count --reuse 0,50,100 \
    --seeds 642371,657763,675121,693371,714157,732997,759547,785597 --rounds 6 --scale 5
  python3 -B check_cli.py "$OUT/order-$run"
done
```

`list-order.csv` 每行是一种策略、一个种子和一个工作协程。用 `short_hash`、`long_hash` 和 `other_hash` 核对两类列表及其他位置，同一组输入的这三列应完全相同。`ordered` 是全序列的摘要。相同种子不保证改变其他配方开关后的三列仍相同。不同顺序分别测量。要在同一轮比较单双目标，完整实验包里有 `list_order.py`。

## 按独立种子看稳定性

配比页可选择 4 批或 12 批输入。也可以用 `--seeds` 传入自己的正整数列表。正式运行选用至少 6 个不同种子时，自动多写两张表。by-seed.csv 对每个种子取各轮配对倍率的中位数，seed-summary.csv 再对这些中位数等权汇总。两张表保留全部版本组合与复用策略。不同种子生成完全相同的消息序列时，网页会提示。冒烟模式只用首个种子，不生成区间。

若 12 个批次可视为独立同分布，排序后取第 3 至第 10 个种子的倍率，构成中位数的约 96.14% 区间。这个区间描述所选模拟分布，无法外推线上比例。对于同一个种子，把轮数从 6 增加到 60 不会增加独立消息批数。多次探索同一批样本时，应换用新种子确认。

## 模拟上游增加的大字段

下面示例测按包长判断的候选。把 `--candidate guard` 换成 `--candidate count`，输出目录换成 `"$OUT/counted-$mode"`，可以用相同的输入测按行数回收的版本。

`--unknown pad` 对每种额外嵌套消息分别计数。在打乱后的第 2、4、6 等条末尾加一个 16 KiB 的未知 STRING 字段，含字段头和长度共 16,391 B。`--unknown front` 与 `--unknown tail` 还会给这一类的每条消息加一个 7 B 的未知 I32 字段。前者放在最前，后者放在最后。其余输入完全相同。生成的结果仍是普通 Thrift 对象，重新编码时会丢弃未知字段。

```sh
for mode in none pad tail front
do
  python3 -B simulate.py "$OUT/fields-$mode" --candidate guard --batch 1600 \
    --weights 48,24,8,20 --shapes 60,20,20 --geometry even --reuse 0,100 \
    --unknown "$mode" --writer sized --seeds 46663,48109,50441,52009 --scale 8
done
```

以上每批有 320 条额外嵌套消息，160 条隔条填充。tail 与 front 两组每批都多出 2,624,800 B。报告单列填充条数、小字段条数和这些新增字段占用的字节数。可另加 `--evolve`，原有演进条数与新增字段分开统计，允许重叠。判断系统吞吐请使用每秒请求数。小批次中某一类只有 1 条时不会给它加大字段。额外填充会增加测试进程占用的内存，按批量、工作协程和参与比较的版本数增长。默认 `none` 完全不添加这批字段。

`--config-only` 导出的 `unknown` 属性由随包模拟器在临时构建的基准代码中识别。新增的 `view` 属性也由模拟器处理。直接运行仓库原有基准，请使用不含这两个属性的配方。

## 一组可替换的假设

```sh
python3 -B simulate.py "$OUT/scenario" \
  --candidate guard --weights 51,28,11,10 --shapes 50,30,20 --batch 1600 \
  --geometry varied --keys mixed --burst 8 --spread --evolve 10 \
  --reuse 0,50,100,OnlyNested,OnlyGroups,EscapeNested \
  --writer both --scale 8 --seeds 2063,4091,6131,8191 --rounds 6
python3 -B check_cli.py "$OUT/scenario"
```

两个实现、两种写法和六种复用策略会运行多轮，需预留时间。先试一个更小的方案可以用 `--writer sized --reuse 0,100`。

- `--weights` 依次为网关、列表、批处理、额外嵌套的相对消息条数。默认 48,24,8,20。以上示例每批有 816、448、176、160 条。改为 60,30,10,0 可以去掉额外压力，同时保留公开样本里的容器。
- `--shapes` 只拆分最后一组，依次为 i32 键的短结构体列表、分组小 Map、十层列表。示例为 80、48、32 条。可按比例填整数，工具会配平总数。
- `--geometry` 可以是 fixed、even、varied、wide 或 skew。后四档对每 16 条同类嵌套消息保持整个块的总字节数。最后不完整的块可能不同。fixed 使用原始样本。
- `--keys` 可单独指定 stable、alternate、phase、churn 或使用 mixed。它控制属性键是否固定、交替、分阶段变化或逐行改变。`--spread` 在原始结构体列表内重分配属性键数。`--burst` 控制同类分块大小。`--evolve` 指定加入未知字段和重排字段的消息百分比。
- `--reuse` 指定每种策略。数字表示每批抽取的复用百分比，条数向下取整。OnlyNested 只复用三类嵌套，OnlyGroups 只复用分组和十层列表，EscapeNested 让三类嵌套使用独立结果，其余复用。
- `--writer` 选 sized 运行 EncodedSize 和 EncodeObject，append 使用 AppendObject，both 将调用方式与实现交叉比较。默认提供足够大的可复用缓冲。用 `--buffer` 设置每次写入的初始容量。
- `--workers 2` 使用两个协程和两个允许的逻辑核。每个协程独占其输入、目标、解码器和输出。可以另给 `--cpu 1,2` 指定核。操作系统、核数、频率、内存限额和其他任务都会影响结果。
- `--scale` 放大每个计时窗口的批数。只跑很短的窗口可能没有触发自动 GC。工具使用 GOGC=100，计时前存在一次主动 GC，正常解码触发的 GC 包含在计时内。
- 中断后回到同一台机器，保留原命令和目录，加 `--resume`。程序重新构建并比对配方、代码、Go 配置及计时参数。完整批次原样保留，未完成的整批按原种子与顺序重测。原来的片段改存为 .interrupted 文件，统计时排除。请勿对一个目录并发启动两个进程。生成完整报告后，复测需用新目录。
- `--config-only` 仅写合成配方，不需要 Go。`--help` 可查看全部参数。

## 如何读结果

同一组种子、同样的消息和顺序，两个实现分别用独立进程常驻，轮换先后、串行计时。每条完整解码都返回可修改对象。读改写包括解码、对对象执行预定操作和写回。工具核对版本间的输入摘要、编辑后总字节数、复用对象的选择摘要和完整工作量。归档包含 PR #8 的 64e56ed 与 b74890f 快照。选择 guard 或 count 时还会在候选上应用 row-guard.patch 或 row-count.patch 中的一份，并根据对应的 guard-proof.json 或 count-proof.json 核对库文件和提交。构建前会核对归档哈希，并统一 Go benchmark 注册项。复用和写入策略只改变测试调用位置，程序核对库文件不变，同一策略两侧的计时源码完全相同。

- 正式单协程运行另有 `costs.csv` 和 `leverage.csv`。前者按具体消息类型与服务拆分。后者在每个种子内计算五类消息的耗时占比，再取中位数和变化范围。如果一类消息占 40% 的耗时，单独把它提速十倍，其余保持不变，整批约为 1.56 倍。这是依据单独逐条计时做的情景估算，不包括缓存或 GC 的连带影响。条数与输入字节占比均按原输入计算，即使操作是重新编码。
- `result.html` 是一页离线报告。展开相应对照查看实现收益和调用方式收益。比较两个提交时应保持调用方式和复用策略相同。
- `comparison.csv` 给出倍率、绝对速度、分配量和配对区间。`workload.csv` 给出每个种子真实生成的条数和输入字节。ByType 和 ByService 分别加总。
- `plan.json` 和 `config.json` 给出实际计时参数与生成配方。`identities.json` 记录计时程序的源码摘要。每组原始记录位于 .jsonl 或 .jsonl.gz 文件中。输入尺寸、各版本原始指标、额外对照分别在 profiles.csv、stats.csv、gains.csv。
- `check_cli.py` 从原始记录重算 CSV 和 HTML，另按配置核对每种服务和每种类型的取整结果、字段演进条数、处理量和先后顺序。可用 `python3 -B client_report.py 结果目录` 从已有输出重新生成页面。

## 怎么判断短测是否可信

报告把先测左侧和先测右侧的倍率分开展示。如果二者差异大，或解码对照中至少一侧有一半的计时窗口没有触发 GC，请用更大的 --scale 复测。无分配的编码一般不会触发 GC。计时器之外执行的预热和主动 GC 不计入吞吐量。environment.json 记录工具链、GOGC、GOMAXPROCS 和继承的 GOMEMLIMIT，跨机器时还需留意硬件与资源配额的差异。

## 复用边界

复用策略必须符合实际调用方式。普通解码的结果可以独立保留。同一 ReusableDecoder 下次解码或 Reset 后，先前的普通字符串和二进制切片不保证仍有效。带 nocopy 标签的字段继续借用输入。每个解码器只供一个协程使用。交给复用解码的目标及其容器需要由调用方独占。

这份工具没有录制、读取或回传真实服务流量的功能。业务逻辑、排队和网络不在计时范围内。生成的负载比例只能检验具体假设，无法推断生产分布。
