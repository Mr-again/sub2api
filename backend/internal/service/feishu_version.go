package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type deploymentComparator interface {
	DeploymentAhead(context.Context, string) (int, error)
}

var releaseNumber = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+$`)
var revisionSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

func (s *FeishuService) versionSummary(ctx context.Context) (updates, failures []string) {
	release, err := s.github.FetchLatestRelease(ctx, githubRepo)
	if err != nil || release == nil || !releaseNumber.MatchString(release.TagName) || !releaseNumber.MatchString(s.build.Version) {
		failures = append(failures, "上游正式版")
	} else if compareVersions(s.build.Version, release.TagName) < 0 {
		updates = append(updates, fmt.Sprintf("上游正式版　v%s → v%s\n请先合并上游变更，再构建定制镜像。", strings.TrimPrefix(s.build.Version, "v"), strings.TrimPrefix(release.TagName, "v")))
	}
	cmp, ok := s.github.(deploymentComparator)
	if !ok || !revisionSHA.MatchString(s.build.Commit) {
		failures = append(failures, "公司部署分支")
	} else if n, err := cmp.DeploymentAhead(ctx, s.build.Commit); err != nil {
		failures = append(failures, "公司部署分支")
	} else if n > 0 {
		updates = append(updates, fmt.Sprintf("公司部署分支　codex/company-deploy\n当前构建 %s 落后 %d 个提交，请检查并重新部署。", s.build.Commit[:9], n))
	}
	return
}

// Check at 09:00 Beijing time. Retry failures and missed ticks within the hour.
// Use the quota monitor's advisory lock because both jobs persist the same JSON state.
func (s *FeishuService) checkVersions(parent context.Context, now time.Time) error {
	now = now.In(time.FixedZone("CST", 8*3600))
	if now.Hour() != 9 || now.Minute()%5 != 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var leader bool
	if err = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(4196202601)").Scan(&leader); err != nil || !leader {
		return err
	}
	c, st, err := readFeishu(ctx, tx, false)
	date := now.Format("2006-01-02")
	if err != nil || !c.Enabled || !c.VersionNotify || st.VersionDate == date {
		return err
	}
	lookup, stop := context.WithTimeout(ctx, 25*time.Second)
	updates, failures := s.versionSummary(lookup)
	stop()
	current, latest, err := readFeishu(ctx, tx, true)
	if err != nil || !current.Enabled || !current.VersionNotify || latest.VersionDate == date {
		return err
	}
	status := "已是最新版本"
	done := len(failures) == 0
	if !done {
		status = strings.Join(failures, "、") + "检查失败"
	}
	// Allow transient API errors to recover before sending a partial report.
	if len(updates) > 0 && (done || now.Minute() >= 15) {
		body := strings.Join(updates, "\n\n")
		if !done {
			body += "\n\n" + status
		}
		if err := feishuSend(ctx, current, "Sub2API 有可用更新", body, "orange"); err != nil {
			status = err.Error()
			done = false
		} else {
			if done {
				status = "升级提醒已送达"
			} else {
				status = "升级提醒已送达，" + status
			}
			done = true
		}
	}
	if done {
		latest.VersionDate = date
	}
	latest.VersionStatus = now.Format("2006-01-02 15:04") + " 北京时间 · " + status
	_, err = tx.ExecContext(ctx, `UPDATE feishu_notifications SET state=state || jsonb_build_object('VersionDate',$1::text,'VersionStatus',$2::text) WHERE id=1`, latest.VersionDate, latest.VersionStatus)
	if err != nil {
		return err
	}
	return tx.Commit()
}
