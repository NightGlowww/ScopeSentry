package common

import (
	"regexp"
	"strings"

	"github.com/Autumn-27/ScopeSentry/internal/models"
	"github.com/Autumn-27/ScopeSentry/internal/utils/rootdomain"
)

var huntdeckTaskNameRe = regexp.MustCompile(`(?i)^huntdeck-([^-]+)-(.+?)-\d{8}-\d{6}(?:$|[-_ ].*)`)

// CleanProjectSlice 去除空白项与重复项并保持原顺序。
func CleanProjectSlice(projects []string) []string {
	if len(projects) == 0 {
		return nil
	}
	out := make([]string, 0, len(projects))
	seen := make(map[string]struct{}, len(projects))
	for _, raw := range projects {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ParseHuntDeckSlug 从 huntdeck-<platform>-<slug>-YYYYMMDD-HHMMSS... 格式的任务名中提取 <slug>。
func ParseHuntDeckSlug(taskName string) string {
	m := huntdeckTaskNameRe.FindStringSubmatch(strings.TrimSpace(taskName))
	if len(m) < 3 {
		return ""
	}
	return strings.TrimSpace(m[2])
}

func extractProjectRootDomains(raw string) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	upper := strings.ToUpper(s)
	if strings.HasPrefix(upper, "ICP:") ||
		strings.HasPrefix(upper, "CMP:") ||
		strings.HasPrefix(upper, "APP:") ||
		strings.HasPrefix(upper, "APP-ID:") {
		return nil
	}
	s = strings.TrimPrefix(s, "*.")
	return rootdomain.ExtractTargets(s)
}

// ResolveBindProject 按优先级推导扫描任务应自动绑定的项目 ID：
//  1. 已显式传 bindProject：直接沿用；
//  2. targetSource == "project" 且 project 切片仅含 1 个有效项目 ID：直接绑定该项目；
//  3. 从目标提取 PSL 根域名，若所有命中的目标无歧义地指向同一项目，则绑定该项目；
//  4. 兜底：若任务名符合 huntdeck-<platform>-<slug>-YYYYMMDD-HHMMSS...，按项目名唯一匹配。
func ResolveBindProject(task *models.Task, projects []models.Project) string {
	if task == nil {
		return ""
	}
	if bp := strings.TrimSpace(task.BindProject); bp != "" {
		return bp
	}
	cleanProj := CleanProjectSlice(task.Project)
	if strings.TrimSpace(task.TargetSource) == "project" && len(cleanProj) == 1 {
		return cleanProj[0]
	}

	if strings.TrimSpace(task.Target) != "" && len(projects) > 0 {
		targetInput := strings.ReplaceAll(task.Target, ",", "\n")
		targetRoots := rootdomain.ExtractTargets(targetInput)
		if len(targetRoots) > 0 {
			domainProjects := make(map[string]map[string]struct{})
			for _, p := range projects {
				if p.ID.IsZero() {
					continue
				}
				pid := p.ID.Hex()
				for _, rd := range p.RootDomains {
					for _, root := range extractProjectRootDomains(rd) {
						set, ok := domainProjects[root]
						if !ok {
							set = make(map[string]struct{})
							domainProjects[root] = set
						}
						set[pid] = struct{}{}
					}
				}
			}

			matched := make(map[string]struct{})
			ambiguous := false
			for _, tr := range targetRoots {
				pids := domainProjects[tr]
				if len(pids) == 0 {
					continue
				}
				if len(pids) > 1 {
					ambiguous = true
					break
				}
				for pid := range pids {
					matched[pid] = struct{}{}
				}
			}
			if !ambiguous && len(matched) == 1 {
				for pid := range matched {
					return pid
				}
			}
		}
	}

	if slug := ParseHuntDeckSlug(task.Name); slug != "" && len(projects) > 0 {
		var exact []string
		var ci []string
		for _, p := range projects {
			if p.ID.IsZero() {
				continue
			}
			name := strings.TrimSpace(p.Name)
			if name == "" {
				continue
			}
			if name == slug {
				exact = append(exact, p.ID.Hex())
			} else if strings.EqualFold(name, slug) {
				ci = append(ci, p.ID.Hex())
			}
		}
		if len(exact) == 1 {
			return exact[0]
		}
		if len(exact) == 0 && len(ci) == 1 {
			return ci[0]
		}
	}

	return ""
}

// ApplyProjectConsistency 规范化 task.BindProject 与 task.Project 切片，并补全可推导的绑定。
func ApplyProjectConsistency(task *models.Task, projects []models.Project) {
	if task == nil {
		return
	}
	task.BindProject = strings.TrimSpace(task.BindProject)
	task.Project = CleanProjectSlice(task.Project)
	src := strings.TrimSpace(task.TargetSource)

	if src == "project" && len(task.Project) == 0 && task.BindProject != "" {
		task.Project = []string{task.BindProject}
	}
	if task.BindProject == "" {
		task.BindProject = ResolveBindProject(task, projects)
	}
	// 对 general/project 任务在 project 为空时保持切片与 bindProject 一致；
	// 检索类来源（asset/RootDomain/subdomain/UrlScan）不回写 project，避免意外收窄计划任务后续轮次的资产筛选范围。
	if task.BindProject != "" && len(task.Project) == 0 && (src == "" || src == "general" || src == "project") {
		task.Project = []string{task.BindProject}
	}
}
