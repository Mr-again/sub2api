# Codex 周额度统计

管理员仪表盘共用日期范围、粒度和刷新按钮。切换「周额度榜」可查看用户的原始份数和折合 Pro 200 用量。点用户查看分段明细，再次点击或选择「返回全站」取消筛选。「最近使用」按折合值独立选 Top 12。此统计不参与扣费、限流或调度。

## 安装和更新

需要 PostgreSQL 14+、Python 3.9+、cron、flock，默认数据库容器名为 sub2api-postgres。部署新版后，在包含完整仓库的部署机上运行下列命令。旧版采样任务也需更新。

```sh
sudo sh deploy/quota/setup.sh
```

脚本会执行测试、幂等应用 253、257 和 install.sql、安装分析脚本、回放留存期数据并更新 /etc/cron.d/sub2api-quota。网关迁移 257 只建统计表和档位历史，不安装定时任务。重复安装不会清空档位或已结算的历史。沿用原采集策略，旧请求日志保留期 1–179 天时会调到 180 天，保留已关闭清理或更长的配置。

- 每 5 分钟复制最新计数，按原观测时间处理，留出 90 秒等待迟到请求。常规刷新用最近约两天的请求替换暂估，额外读取之前 7 天作为校准上下文。停机后从上次成功位置补算。
- 每日 02:17 保留原有样本分析与留存清理。旧版跨档位的 quota.fits 和 quota.estimates 不用于仪表盘。历史留存由 quota.policy.days 控制，默认 180 天。
- 后台任务只读计数、请求标识、模型、Token 数、档位和时间等元数据。报表不含请求内容或凭证。使用 15 分钟桶保留非整点时区的小时边界。每次结果在单个事务中发布。查询只读预汇总，按请求时间归类。
- 仅统计 OpenAI 主额度池的 OAuth/Setup Token 文本请求。排除 API Key、独立 Spark 额度、图片/视频计费以及无 Token 的占位记录。

## 口径

1 份等于一张该档账号当期完整周额度。原始份数按用户、档位累加。对相同模型及相同 Token 组合，折合份数等于原档份数乘以同期 Pro 200 预测百分点，再除以原档同期预测百分点。Pro 200 直接按原始份数计。比率逐请求计算，表中展示该行原档合计与折合合计之比。查询日期不改变系数。

账号页和统计共用 plan_type，pro、chatgptpro 对应 Pro 200，prolite 对应 Pro 100，promax 对应 Pro 500。未知的新 SKU 保留独立键，未知档位不参与校准。257 开始记录账号档位变化。安装前没有变更记录的请求按首次记录的档位推算，用星号标记。需要更正时，只在有历史依据时向 quota.tier_events 追加 source 为 manual 的记录，指定 account_id、effective_at、经 quota.plan_key 规范化的 tier。记录持续到下一次档位事件，临时修正需同时补上结束时的恢复记录。下一次刷新自动从更正时间起回放，不会修改账号凭证。

- 对同账号请求，优先使用可唯一匹配且相差不足 5 分钟的响应头时间关联读数。跨重置、换档、异常或超过 6 小时的观测缺口重新起算。首次跳变以前可能只覆盖部分工作量，不作为完整窗口。相同计数的后续请求累计到下一次跳变。
- 使用不重叠的 5–8 点、最长 24 小时、单模型窗口。按档位、模型和加速/长上下文类型拟合非负输入、输出、缓存读写权重。共线时仅对相似 Token 结构使用单位消耗中位数。至少 20 个训练窗口、2 个独立账号支持，留出时间末尾 20% 且至少 5 个窗口验证，总绝对误差除以真实百分点总和不得超过 15%。
- 多账号连续同向偏移超过 30%，且后续两个独立窗口验证改善时切段。单账号连续异常只隔离该账号。超过 3 天的样本缺口或超过 14 天的跨度也切段，不从失效版本借用系数。未闭合窗口最多沿用最后有效样本后 24 小时的系数暂估。
- 单模型单用户的可信增量直接归属。多用户按预测权重分摊，单模型且各请求 Token 组成完全成比例时可用相对工作量。无法分配或显著超出预测的增量单列「未归属」。站外使用与并发跨界无法仅凭百分比精确辨别。
- 「待估」为没有可靠原始份数的请求，「待折算」已有原始份数但缺少可用比例。这两类均不计入折合总量。「暂估」已用同期模型估值，后续可修正。已折算请求占比衡量覆盖率，不能作为精度指标。

## 运维验证

```sql
SELECT id,computed_at,starts,ends,reason FROM quota.runs ORDER BY id DESC LIMIT 5;
SELECT * FROM quota.tiers ORDER BY account_id,effective_at;
SELECT tier,basis,sum(requests),sum(native),sum(equivalent)
FROM quota.hourly WHERE superseded_by IS NULL GROUP BY tier,basis;
```

迟到日志或人工纠错可有界回放。时间带 UTC 偏移，按 15 分钟对齐，左闭右开。只回放仍有请求和观测依据的日期。回放保留被替代的汇总记录并关联新版本，报表仅读取活动记录。quota.runs.factors 保留拟合参数、样本量和误差。

```sh
sudo flock /run/sub2api-quota-fit.lock python3 /opt/sub2api/quota/weekly_job.py \
  --since 2026-12-13T00:00+08:00 --until 2026-12-20T00:00+08:00
```

在 deploy/quota 目录执行 `python3 -B -m unittest` 验证分摊和历史换算。在 backend 目录设置 WEEKLY_QUOTA_TEST_DSN 为独立空 PostgreSQL 测试库连接串后，执行 `go test -tags unit ./internal/repository -run TestWeeklyQuotaPostgres` 验证迁移、分组、时区和榜单。
