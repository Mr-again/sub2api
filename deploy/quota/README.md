# Codex 额度分析

在使用 sub2api-postgres 容器、Python 3、cron 和 flock 的部署机运行
`sudo sh deploy/quota/setup.sh`。重复安装不会清除历史。新网关需要先建表，
部署脚本与应用迁移共用 253 号 SQL。已有请求日志策略 1–179 天提高到 180 天，
保留关闭清理和更长的配置。其他运维日志、定价、账号调度和备份不变。

每五分钟复制最新额度，保留真实观测时间。account 为账号状态变更，
header 为新版网关收到可用周额度的响应头，timer 为快照。并发写入达到上限或
数据库失败时记录日志，不阻塞计费。可用 account_id 和 request_id 关联
usage_logs，重试、无可用 ID 和失败请求不保证一一对应。

每 5 分钟重算近两天的 1、5 点样本及进度。每天 02:17 按服务器时区全量分析。手动重算用
`python3 /opt/sub2api/quota/analyze.py`。quota.policy.days 控制新增数据
（默认 180 天），分析每次重算最近 30 天。样本只用有实际更新的观察区间。
按账号单独切分，刷新跨界段不进入样本。首段可能不完整。周期边界为检测到变化
的时刻，报表归类按请求记录时间，无法精确还原并发跨界请求。

```sql
SELECT * FROM quota.cycles ORDER BY starts DESC;
SELECT * FROM quota.breakdown WHERE account_id IN (4,6,7) AND user_id=2;
SELECT * FROM quota.samples WHERE kind='5' ORDER BY starts DESC LIMIT 20;
SELECT * FROM quota.fits ORDER BY day DESC;
SELECT * FROM quota.estimates ORDER BY starts DESC LIMIT 50;
```

额度单位为百分点。1、5、10 点以及小时、日窗口分别累计到首个达到阈值的读数。
训练只用非重叠的 5 点样本，超过 8 点或 24 小时的跨度剔除。只对占至少
8 个样本用量 5% 以上的模型拟合，剔除未建模用量超过 2% 的样本。按结束时间
前 80% 拟合，后 20% 验证。holdout_error 是总绝对误差除以验证集总额度，
并非单个模型误差。low/high 是 100 次重采样的近似区间。少量、共线样本不出系数。

工作量以百万等效输入计。按请求的输入、输出、缓存读取与创建费用之和除以该次输入单价。
90 秒内恢复的单点回退在重置时间稳定时平滑。仪表盘正式拟合不足时，至少两个占比 95% 的 1 点样本可供初估。
此口径用于比较文本模型，不是实际收费。模型费率或使用结构变化会影响系数。
estimated_pct 为独立预测，不强制分摊到 100%，没有系数时为空。
按 Pro 200 估算成本为 estimated_pct × 200 × 12 ÷ 52 ÷ 100。
