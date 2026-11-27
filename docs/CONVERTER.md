# 谱面转换器（levelconv）

`levelconv` 把 GarupaEditor 的 Garupa JSON 与 Bestdori 官方谱面 JSON 转换为 Ex-Garupa 引擎读取的 Sonolus LevelData。输出格式由引擎约定（`sonolus-notgarupa-engine/docs/LEVEL_DATA.md`）；行为依据与引擎相同：原作 → GarupaEditor simulator 的扩展（`simulator-check`，7fe388f）。

## 输入与职责

- 输入格式：GarupaEditor 的 Garupa JSON（`BPM`、`SV`、`Single`、`Flick`、`Skill`、`Directional`、`Slide`，`Slide.connections` 可含 `Hidden`；`Header #HABAHIRO` 与 `System #LANE_CHANGE`），也接受 Bestdori 官方谱面 JSON（先转换为 Garupa JSON）。
- 原作 Long 只由 Slide 的 `"long": true` 标记产生，且必须是 Long 形状（两个节点、Single/Skill 头、尾在头之后；Single/Skill/Flick 尾与头同 lane 同宽，Directional 尾从头部所在 lane 起（`lane` 相同、头部单宽），可向方向跨多个 lane，即原作 Long 的多方向键结尾）；不带标记的同 lane 两节点 Slide 是原作 Slide。Bestdori 的 `Long` 必须是 Long 形状，转换为带标记的 Slide。
- 除 Directional 外，宽度大于 1 的音符（含 Hidden 节点）需要 `#HABAHIRO` 头；非 Directional 宽度不得超过 7（Slide 中的 Directional 节点可以）。Directional 必须给出宽度与方向。
- `timingGroup`（GarupaEditor `parseTimingGroup`）：缺省、`null`、空字符串、`#Global`、`#0` 与数字 0 都表示全局组；其他数字 n 按四舍五入（负数取 0）读作 `#n`；其他字符串去掉首尾空白后原样使用。Slide 节点写全局组时与缺省相同，沿用所属 Slide 的组（GarupaEditor 节点的组缺省才继承 Slide 的组，全局组读作缺省）。GarupaEditor 拒绝不符合 `^#[A-Za-z0-9 -]+$` 的组名，转换器不做这项检查。
- 转换器 `levelconv`（Go，离线）把谱面转换为 Sonolus LevelData，并完成所有只依赖谱面的计算：Long 规整、Slide 链、方向滑键成组、同时押线配对、计分单位顺序、TimingGroup/SV 时间轴、每个音符的命中时刻与轴坐标。
- 引擎只做与运行时设置（音符速度、音符大小、屏幕比例）和输入相关的计算，因此凡是只依赖谱面的结果都在这里算好写进关卡数据。

GarupaEditor 与原作的差异分类（同位置排序、Long 与 Slide 的区分、Slide 族 A/B 等）见引擎的 `docs/ENGINE_DESIGN.md` §1.1，其中“转换器”列出的处理由本项目实现。

## 官方 BMS 谱面

`BMSToGarupaJSON`（`levelconv/bms.go`）把原作 BMS 谱面（Bestdori 的 musicscore 文件）转换为 Garupa JSON，按原作 `NoteBatchInformationListFactory.CreateNoteBatchInformationList` 的流程：`MusicScoreBezierConverter` 把曲线控制音符展开为 Slide 节点（在 200 个采样点上按 float32 计算、量化到 3 单位、合并同位置、按 2° 角度剔除，节点 lane 为四舍五入到偶数的 lane 加百分之一偏移），`NoteDataBMSBuilder` 把谱面行读成音符（同按键同位置先到者有效），再做 Long 配对、Slide A / B 族（同位置按条目逆序）、HABAHIRO 宽音符合并、方向键成组与 Add。输出为 `Single` / `Skill` / `Flick` / `Directional`、带 `long` 的 Slide（Long）、Slide（曲线节点为 `Hidden`，lane 带百分之一偏移）、`Header #HABAHIRO` 与 `System #LANE_CHANGE`；Fever 不输出。原作 Long 的多方向键结尾（long_end_dir_flick 加 add_long_dir_flick）输出为带多宽 Directional 尾的 Long。786 SPECIAL（HABAHIRO、曲线、换道）的计分单位数与原作 CN 客户端的音符图一致（618）。回归用例是 `levelconv/testdata/bms/` 中的官方谱面（`782_game_changer_special.txt`、`786_miracle_april_habahiro_special.txt`、`poppin_shuffle_special.txt`，即 Bestdori 的 musicscore 文件），它们不随仓库发布；缺少时相应测试跳过。

## 同时押线

同时押线按 GarupaEditor 的批激活流程在转换器中离线计算：每批先连前端、待处理的尾按作者位置接到第一个前端、同时结束的尾两两相连（每次激活一对，无收尾补连）；尾在判定线时钟越过其时刻时过期，而批在命中前一个到达时间激活，所以过期随音符速度变化：转换器对音符速度选项的每个取值（1.0–12.0，步长 0.1）各配对一次，只在部分速度下存在的线带 `speedMin`、`speedMax`（十分位）输出，`SimLine` 只在当前速度落在其中时生成。常规谱面所有线在全部速度下相同；只有两对以上的尾同时结束等少见情况才产生受速度限制的线。端点是方向键音符（原作 GameNoteType 10–19 中会成为同时押线端点的只有方向键音符：Long / Slide 的根为 Long / SlideA / SlideB，Slide 多宽方向键的 Add 成员为 20–23，尾端视为 None）时，该端输出 `aNoMargin` / `bNoMargin`：音符皮肤的同时押线边距（TYPE7 为 1.1）不收缩这一端。

## 扩展路径（投影）

GarupaEditor 把原作无法表示的条目放到扩展（投影）路径（`garupaChartConstruction` 的 `originalItemIndices`），转换器按同一规则判断（`projectedItem`），结果决定批内排序键（投影音符用跨度中心）与按钮端点，从而影响批次顺序、方向键成组、同时押线与实体次序：

- 音符或任一 Slide 节点超出原作七个按钮（小数 lane、场外 lane、宽度 > 7）；
- Slide 的头或尾为 `Hidden`；
- Slide 的最后一个节点之前有 `Flick` 或 `Directional`（头部或中间的手势节点，GarupaEditor 1e92f314）；
- 负 BPM 下 Slide 节点时间逆序；
- 所在时间组的 SV 会改变该音符（或任一 Slide 节点）的运动（`timingGroupAxisAffectsNote`：从命中前一个到达时间到命中后 13/60 s 之间有非 1 的速度，或此前的轴前缀最大值超过起点处的轴）。

最后一条中 GarupaEditor 用本次游玩的到达时间（`GetNoteArrivalSeconds`，随音符速度变化）。转换器做不到：投影结果决定实体次序与方向键成组，这些写在关卡数据里，而关卡数据在玩家选择音符速度之前就已生成。转换器固定使用默认音符速度 5.0 的到达时间 3.5 s。两者只在 SV 的影响恰好落在命中前 3.5 s 与命中前（该速度的）到达时间之间时不同；即便判断不同，也只影响偶数宽、位于七个按钮内的音符的排序键与端点（单宽和奇数宽音符在两条路径上相同）。

## 验证

官方谱面的实体数与同时押线（按拍与 lane 比较）在对照 GarupaEditor 算法检查后版本修改前后逐条一致；单元测试覆盖 Long 标记、HABAHIRO、方向键成组、IntroSort、宽方向尾押线重定位、随速度变化的尾配对、时间组别名与手势节点 Slide 的投影判断（`go test ./...`）。
