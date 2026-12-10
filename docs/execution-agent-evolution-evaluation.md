# Execution/Agent 演进评估决策记录（批次 W2b/c/d，2026-12-06）

本文登记批次 W2 三项评估的证据、分析与决策。评估对象为契约中登记的 v1 非目标项；
结论均为**暂缓（defer）**，附触发重估的条件。决策依据为当前生产需求驱动、
复杂度成本与既有安全模型的边际收益分析。

## W2b 跨介体编排（DAG）

**现状**：Runbook→Agent 同介体约束——全部步骤必须命中同一 medium，跨介体显式失败并列出冲突 ID（execution-agent-contract §约束）。

**评估**：
- 真实跨介体场景存在但稀少：如"jumpbox 诊断 → k8s pod 内执行 → 数据库只读核验"串联。当前可用**多任务分解**替代（人工或 AI 按序创建多个任务），语义损失有限。
- DAG 编排成本高昂：部分失败语义（跨介体步骤成败交织时的状态归因）、补偿/回滚边界、租约跨介体生命周期耦合、审计 blast-radius 跨域追踪，每一项都会显著放大执行状态机复杂度。
- 同介体约束的隐性价值：单任务的执行域、凭据域、审计域一致，人工确认时的风险认知边界清晰。跨介体打破这一致性，确认语义必须重新设计。

**决策：暂缓**。同介体显式失败行为保留。**重估触发条件**：出现 ≥3 个无法多任务分解的真实跨介体 Runbook 需求，或 AI 自动编排链路明确要求单事务跨域执行。

**2026-12-14 解除（批次 13）**：用户在知情触发条件未形式化达成下决策推进——评估写就时的核心场景"jumpbox 诊断 → k8s pod 执行 → 数据库只读核验"在批次 11/12 落地后全部可执行，同介体约束成为唯一缺口，上下文已实质变化。落地形态：步骤级介体绑定+物化依赖图+步骤驱动调度+CAS 认领+drain 终态语义，契约见 execution-agent-contract §跨介体 DAG 编排。评估警示项的处置：部分失败语义=fail-fast 门+drain；补偿边界=逆拓扑串行回滚链；租约耦合=CAS 步骤级解耦；审计 blast-radius=步骤级 medium_id+depends_on 全物化可溯。

## W2c mTLS / CA

**现状**：Bearer Agent Token 鉴权；token 文件 0600；`public_key` 字段已持久化但不参与鉴权（前向兼容预留）。

**评估**：
- mTLS 的核心增益：防 token 窃取重放、双向身份验证、免密轮换。但边际收益受限于：token 传输已受 TLS 保护（部署前提）；窃取 token 需要主机入侵，而主机入侵同样泄露 mTLS 私钥——除非私钥入 TPM/HSM，这对 v1 jumpbox 场景不现实。
- 成本：CA 签发/轮换基础设施、agent bootstrap 复杂度（CSR 流程）、Windows 开发环境摩擦、证书过期运维。当前单槽串行小规模部署下投入产出比低。
- token 模型的残余风险（窃取重放）有更便宜的缓解路径：短 TTL + 定期轮换 + 吊销列表——若未来威胁模型升级，应先走这条路而非直接上 mTLS。

**决策：暂缓**。`public_key` 字段保留作前向兼容；token 安全底线（0600/不入日志/失效人工重注册）维持不变。**重估触发条件**：agent 部署规模超过单管理员可手工轮换阈值（~20 台），或合规要求双向身份验证。

**部分解除登记（2026-12-10，批次 10）**：按本评估推荐的便宜缓解路径落地——token TTL（30 天）+心跳内主动轮换（7 天窗口/72h 宽限/1h 铸币节流）+显式吊销列表，见 ops/execution-agent-contract.md §4.4。**mTLS 本身仍暂缓**，重估触发条件不变；轮换基建投产后 token 窃取重放的残余风险已大幅收窄，mTLS 边际收益进一步下降。

## W2d kubernetes_pod / cloud_run_command / database_readonly 真实执行适配

**现状**：三类型为注册枚举；种子 Spec 只面向 jumpbox/target_host 只读 Linux 诊断。契约明确"不代表其他类型已有真实 Adapter"。

**评估**：
- **kubernetes_pod**：经 client-go exec 子系统。成本面：kubeconfig/ServiceAccount 凭据生命周期管理、RBAC 收敛（exec 权限是高危授权）、client-go 依赖面（版本矩阵维护成本）。独有问题：pod 瞬时性与租约语义的冲突（pod 重建即执行上下文消失）。
- **cloud_run_command**：厂商强绑定（华为 ECS RunCommand / AWS SSM / 阿里云助手），每厂商独立适配器 + 凭据委托链。独有问题：命令执行结果回传轮询周期与租约过期语气的对齐、厂商侧执行审计与平台审计的一致性核验。
- **database_readonly**：只读 SQL 执行。成本面最高：SQL 解析级只读强制（并非简单禁写关键词——CTE/函数副作用/锁语义）、连接凭据管理、结果集数据泄露面（查询结果本身即敏感数据，脱敏边界需按列类型设计）、行数/字节截断策略。这一项的安全模型与其余执行类型完全不同，实质是独立子项目。

**决策：三项均暂缓**，按独立子项目对待而非统一适配。**重估触发条件**：出现具体场景需求时单独立项，优先顺序建议 cloud_run_command（复用既有云账号凭据链）→ kubernetes_pod → database_readonly（安全模型最重，最后做）。适配挂接点已备好：MediumType 分发接缝 + CommandSpec.medium_types 声明。

**解除登记（2026-12-10，批次 9）**：cloud_run_command 已按建议首位解除暂缓落地——华为云 COC 适配（execution_mode=adapter 平台直连 worker，无 lease 设计，凭据复用 integration+Vault 链）。原警示两项已如实承接：结果回传轮询与租约过期对齐问题因无 lease 设计消解（兜底超时预算替代）；厂商侧审计与平台审计一致性核验登记为运维手动项。kubernetes_pod/database_readonly 仍暂缓。

**解除登记（2026-12-10，批次 11）**：kubernetes_pod 已落地——手写 WebSocket exec 协议（v4.channel.k8s.io，**未引入 client-go**，依赖面决策）+最小 kubeconfig 静态形态解析（exec-plugin v1 不支持如实登记）。原警示承接：pod 瞬时性=流中断即失败语义登记契约；RBAC 收敛指引写入契约；API 崩溃孤儿执行经兜底扫描收敛。database_readonly 仍暂缓。契约见 ops/execution-agent-contract.md 文末专节。契约见 ops/execution-agent-contract.md 文末专节。

## 登记位置

- 契约非目标段（execution-agent-contract §非目标）保留原登记，本文补充决策推理。
- 三项均属"评估后决策=暂缓"，无代码变更；执行闭环主链路行为不变。

---

## 实施登记补遗（2026-12-10）

- 批次 12 database_readonly 已落地（暂缓解除）：按 W2d 评估的完整形态实施——
  数据库原生 READ ONLY 事务内核级强制（非关键词黑名单，CTE/写函数/SELECT FOR UPDATE 全覆盖）、
  驱动级绑定变量编译（注入构造上不可能）、三层类型感知脱敏（列类型/列名启发/内容模式，
  先于截断）、三层截断强制（500 行/4KB 单值/256KB 总量）。pg+mysql 双引擎。
  纵深边界如实登记：平台强制为第二道，DBA 只读角色配发仍是第一道；未经真实实例联调。
  详见 ops/execution-agent-contract.md §database_readonly。
