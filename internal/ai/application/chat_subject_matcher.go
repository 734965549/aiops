package application

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	subjectQuotedPattern     = regexp.MustCompile(`"([^"\r\n]{2,100})"|“([^”\r\n]{2,100})”|「([^」\r\n]{2,100})」|『([^』\r\n]{2,100})』|'([^'\r\n]{2,100})'`)
	subjectTokenPattern      = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9_-]{1,99}`)
	subjectDatePattern       = regexp.MustCompile(`^(?:\d{4}[-/]\d{1,2}[-/]\d{1,2}|\d{4}-\d{1,2}-\d{1,2}T\d{1,2}(?::\d{2})?.*)$`)
	subjectResourceClassNoun = `(?:MySQL|PostgreSQL|PG|RDS|ECS|Redis|MongoDB|Kafka|实例|节点|主机|服务器|数据库|从库|主库|Pod|pod|集群|资源|服务)`
	subjectMultiPattern      = regexp.MustCompile(`(?:[2-9]|[1-9][0-9]+|[两二三四五六七八九十]+|多|几)\s*(?:个|台|套|组)\s*` + subjectResourceClassNoun)
	subjectClassPattern      = regexp.MustCompile(`(?:[0-9]+|[一二两三四五六七八九十]+|几|多|所有|全部)\s*(?:个|台|套|组)\s*` + subjectResourceClassNoun + `|(?:所有|全部|这些|那些|几|多)?\s*(?:MySQL|PostgreSQL|PG|RDS|ECS|Redis|MongoDB|Kafka)\s*(?:从库|主库|实例|节点|主机|服务器|数据库|集群)`)
	subjectPlainStopwords    = map[string]bool{
		"cpu": true, "memory": true, "mem": true, "disk": true, "io": true, "network": true,
		"rds": true, "ecs": true, "mysql": true, "postgres": true, "postgresql": true, "pg": true,
		"redis": true, "kafka": true, "mongodb": true, "mongo": true, "elasticsearch": true,
		"elb": true, "evs": true, "obs": true, "dcs": true, "dms": true, "vpc": true, "eip": true,
		"k8s": true, "pod": true, "pods": true, "node": true, "nodes": true, "sql": true,
		"slow": true, "query": true, "queries": true, "error": true, "errors": true, "warn": true,
		"warning": true, "info": true, "fatal": true, "debug": true, "trace": true, "http": true,
		"https": true, "api": true, "url": true, "dns": true, "tcp": true, "tls": true, "ssl": true,
		"oom": true, "jvm": true, "app": true, "apps": true, "application": true, "service": true,
		"services": true, "instance": true, "instances": true, "resource": true, "resources": true,
		"alert": true, "alerts": true, "alarm": true, "metric": true, "metrics": true, "log": true,
		"logs": true, "status": true, "time": true, "timeout": true, "today": true, "yesterday": true,
		"tomorrow": true, "morning": true, "afternoon": true, "evening": true, "night": true,
		"hour": true, "hours": true, "minute": true, "minutes": true, "day": true, "days": true,
		"week": true, "weeks": true, "second": true, "seconds": true, "last": true, "recent": true,
		"what": true, "why": true, "how": true, "the": true, "and": true, "for": true, "with": true,
		"from": true, "this": true, "that": true, "please": true, "check": true, "show": true,
		"help": true, "look": true, "about": true, "database": true, "db": true, "server": true,
		"hello": true, "world": true, "thanks": true, "thank": true, "you": true, "okay": true, "ok": true,
		"good": true, "bye": true, "hi": true, "hey": true,
	}
)

// extractSubjectCandidateTerms 从问题中提取候选词：引号内容、含 -/_ 的英文数字串、
// 或长度 >=10 且同时含字母数字的实例 ID；过滤日期、纯数字串与普通英文单词。
func extractSubjectCandidateTerms(question string) []string {
	question = strings.TrimSpace(question)
	if question == "" {
		return nil
	}
	out := make([]string, 0, subjectMaxCandidateTerms)
	seen := map[string]bool{}
	add := func(raw string) {
		value := strings.TrimSpace(raw)
		value = strings.Trim(value, "-_")
		if utf8.RuneCountInString(value) < 2 || utf8.RuneCountInString(value) > subjectTermMaxRunes {
			return
		}
		key := strings.ToLower(value)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, value)
	}

	for _, match := range subjectQuotedPattern.FindAllStringSubmatch(question, -1) {
		for i := 1; i < len(match); i++ {
			if strings.TrimSpace(match[i]) != "" {
				add(match[i])
				break
			}
		}
		if len(out) >= subjectMaxCandidateTerms {
			return out
		}
	}
	for _, token := range subjectTokenPattern.FindAllString(question, -1) {
		if len(out) >= subjectMaxCandidateTerms {
			break
		}
		candidate := strings.Trim(token, "-_")
		if utf8.RuneCountInString(candidate) < 3 || subjectDatePattern.MatchString(candidate) {
			continue
		}
		if !hasSubjectLetter(candidate) {
			continue
		}
		hasSeparator := strings.ContainsAny(candidate, "-_")
		hasDigit := strings.IndexFunc(candidate, unicode.IsDigit) >= 0
		plainName := utf8.RuneCountInString(candidate) >= 4 && !subjectPlainStopwords[strings.ToLower(candidate)]
		if hasSeparator || (utf8.RuneCountInString(candidate) >= 10 && hasDigit) || plainName {
			add(candidate)
		}
	}
	return out
}

func hasSubjectLetter(value string) bool {
	for _, r := range value {
		if unicode.IsLetter(r) && r < unicode.MaxASCII {
			return true
		}
	}
	return false
}

func subjectRequestsMultiple(question string) bool {
	if subjectMultiPattern.MatchString(question) {
		return true
	}
	for _, keyword := range []string{"多个", "多台", "几个", "几台", "这些", "那些", "所有", "全部", "分别", "各自", "批量"} {
		if strings.Contains(question, keyword) {
			return true
		}
	}
	return false
}

func isResourceClassQuestion(question string) bool {
	return subjectClassPattern.MatchString(strings.TrimSpace(question))
}

// questionLooksLikeChangeQuery 判定问题是否在问发版/变更（而不是诊断某台资源）。
// 此类问题中候选词可能是未登记在 CMDB 的应用 ID/名称（如 app-e2e），资产未命中不能
// 直接判定“没有发版记录”，应交给 changes.list 的 application_id/keyword 继续核查。
func questionLooksLikeChangeQuery(question string) bool {
	question = strings.ToLower(strings.TrimSpace(question))
	for _, keyword := range []string{"发版", "发布", "上线", "变更", "回滚", "版本", "release", "deploy", "change"} {
		if strings.Contains(question, keyword) {
			return true
		}
	}
	return false
}

type subjectMatch struct {
	asset AssetDetail
	term  string
	rank  int
	match string
}

func subjectMatchRank(asset AssetDetail, term string) (int, string) {
	term = strings.ToLower(strings.TrimSpace(term))
	if term == "" {
		return -1, ""
	}
	fields := []string{asset.Name, asset.CloudID, asset.AssetID}
	for _, field := range fields {
		if strings.EqualFold(strings.TrimSpace(field), term) {
			return 0, "exact"
		}
	}
	for _, field := range fields {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(field)), term) {
			return 1, "prefix"
		}
	}
	for _, field := range fields {
		if strings.Contains(strings.ToLower(strings.TrimSpace(field)), term) {
			return 2, "contains"
		}
	}
	return -1, ""
}

func isSubjectResourceAsset(asset AssetDetail) bool {
	if strings.EqualFold(strings.TrimSpace(asset.AssetType), "application") {
		return false
	}
	if asset.AssetType != "" && !strings.EqualFold(strings.TrimSpace(asset.AssetType), "resource") {
		return false
	}
	return subjectAssetLookupID(asset) != ""
}

func isSubjectApplicationAsset(asset AssetDetail) bool {
	return strings.EqualFold(strings.TrimSpace(asset.AssetType), "application") &&
		strings.TrimSpace(asset.AssetID) != ""
}

func subjectApplicationMatchRank(asset AssetDetail, term string) (int, string) {
	term = strings.ToLower(strings.TrimSpace(term))
	if term == "" {
		return -1, ""
	}
	fields := []string{asset.Name, asset.AssetID}
	for _, field := range fields {
		if strings.EqualFold(strings.TrimSpace(field), term) {
			return 0, "exact"
		}
	}
	for _, field := range fields {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(field)), term) {
			return 1, "prefix"
		}
	}
	for _, field := range fields {
		if strings.Contains(strings.ToLower(strings.TrimSpace(field)), term) {
			return 2, "contains"
		}
	}
	return -1, ""
}

func subjectApplicationFromAsset(asset AssetDetail, match string) SubjectApplication {
	return SubjectApplication{
		AssetID:       strings.TrimSpace(asset.AssetID),
		Name:          strings.TrimSpace(asset.Name),
		Environment:   strings.TrimSpace(asset.Environment),
		Namespace:     strings.TrimSpace(asset.Namespace),
		ServiceNames:  append([]string(nil), asset.ServiceNames...),
		ResourceCount: asset.ResourceCount,
		Match:         match,
	}
}

func sortedSubjectMatches(source map[string]subjectMatch) []subjectMatch {
	out := make([]subjectMatch, 0, len(source))
	for _, match := range source {
		out = append(out, match)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].rank != out[j].rank {
			return out[i].rank < out[j].rank
		}
		nameI := strings.ToLower(strings.TrimSpace(out[i].asset.Name))
		nameJ := strings.ToLower(strings.TrimSpace(out[j].asset.Name))
		if nameI != nameJ {
			return nameI < nameJ
		}
		return strings.TrimSpace(out[i].asset.AssetID) < strings.TrimSpace(out[j].asset.AssetID)
	})
	return out
}

func exactSubjectMatches(matches []subjectMatch) []subjectMatch {
	out := make([]subjectMatch, 0, len(matches))
	for _, match := range matches {
		if match.rank == 0 {
			out = append(out, match)
		}
	}
	return out
}

func subjectApplicationsFromMatches(matches []subjectMatch, limit int) []SubjectApplication {
	out := make([]SubjectApplication, 0, limit)
	for _, match := range matches {
		if len(out) >= limit {
			break
		}
		out = append(out, subjectApplicationFromAsset(match.asset, match.match))
	}
	return out
}

func subjectAssetLookupID(asset AssetDetail) string {
	if id := strings.TrimSpace(asset.AssetID); id != "" {
		return id
	}
	return strings.TrimSpace(asset.CloudID)
}

func subjectCandidateFromAsset(asset AssetDetail, match string) SubjectCandidate {
	return SubjectCandidate{
		AssetID:           strings.TrimSpace(asset.AssetID),
		Name:              strings.TrimSpace(asset.Name),
		CloudResourceID:   strings.TrimSpace(asset.CloudID),
		CloudResourceType: strings.TrimSpace(asset.CloudType),
		AccountID:         strings.TrimSpace(asset.AccountID),
		Region:            strings.TrimSpace(asset.Region),
		Source:            strings.TrimSpace(asset.Source),
		Verified:          asset.Verified,
		TrustLevel:        strings.TrimSpace(asset.TrustLevel),
		Match:             match,
	}
}

func subjectCandidateFromResource(resource *AssetContext, match string) SubjectCandidate {
	if resource == nil {
		return SubjectCandidate{}
	}
	return SubjectCandidate{
		AssetID:           strings.TrimSpace(resource.ResourceID),
		Name:              strings.TrimSpace(resource.Name),
		CloudResourceID:   strings.TrimSpace(resource.CloudResourceID),
		CloudResourceType: strings.TrimSpace(resource.CloudResourceType),
		AccountID:         strings.TrimSpace(resource.AccountID),
		Region:            strings.TrimSpace(resource.Region),
		Source:            strings.TrimSpace(resource.Source),
		Verified:          resource.Verified,
		Match:             match,
	}
}

// resolveQuestionSubject 只做确定性资源识别；返回 handled=false 表示问题没有资源候选词
// 且不是“一类对象”反问场景，调用方应按原有页面上下文流程继续。
