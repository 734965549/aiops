package application

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	analysisRecentPattern   = regexp.MustCompile(`(?:最近|近|过去)\s*([0-9]{1,3}|[零一二两三四五六七八九十百]+)\s*(分钟|分|小时|个小时|钟头|天|日|周|星期|个月|月)`)
	analysisHalfHourPattern = regexp.MustCompile(`(?:最近|近|过去)?\s*半\s*个?\s*小时`)
	analysisFullDatePattern = regexp.MustCompile(`([0-9]{4})\s*[-/.年]\s*([0-9]{1,2})\s*[-/.月]\s*([0-9]{1,2})\s*日?`)
	// 完整日期时间跨天范围：YYYY-MM-DD HH:MM–YYYY-MM-DD HH:MM（前端“分析这段”预填问题使用）。
	analysisFullDateTimeRangePattern     = regexp.MustCompile(`([0-9]{4})\s*[-/.年]\s*([0-9]{1,2})\s*[-/.月]\s*([0-9]{1,2})\s*日?\s*([0-9]{1,2})\s*[:：]\s*([0-9]{2})\s*[-–—~～至到]\s*([0-9]{4})\s*[-/.年]\s*([0-9]{1,2})\s*[-/.月]\s*([0-9]{1,2})\s*日?\s*([0-9]{1,2})\s*[:：]\s*([0-9]{2})`)
	analysisMonthDayPattern              = regexp.MustCompile(`([0-9]{1,2})\s*月\s*([0-9]{1,2})\s*[日号]`)
	analysisNumericMonthDayPattern       = regexp.MustCompile(`(?:^|[^0-9A-Za-z_/-])([0-9]{1,2})[-/]([0-9]{1,2})`)
	analysisRangeAfterDateColonPattern   = regexp.MustCompile(`^\s*(?:的|在|从)?\s*([0-9]{1,2})[:：]([0-9]{2})\s*[-–—~～至到]\s*([0-9]{1,2})[:：]([0-9]{2})`)
	analysisRangeAfterDateDianPattern    = regexp.MustCompile(`^\s*(?:的|在|从)?\s*([0-9]{1,2})\s*点\s*(?:(半)|([0-9]{1,2})\s*分?)?\s*[-–—~～至到]\s*([0-9]{1,2})\s*点\s*(?:(半)|([0-9]{1,2})\s*分?)?`)
	analysisPeriodAfterDatePattern       = regexp.MustCompile(`^\s*(凌晨|早上|上午|中午|下午|傍晚|晚上|晚间|夜间)`)
	analysisRelativeDayPeriodPattern     = regexp.MustCompile(`(今天|今日|昨天|昨日|前天)\s*(凌晨|早上|上午|中午|下午|傍晚|晚上|晚间|夜间)`)
	analysisRelativeDayColonRangePattern = regexp.MustCompile(`(今天|今日|昨天|昨日|前天)\s*(?:的|在|从)?\s*([0-9]{1,2})[:：]([0-9]{2})\s*[-–—~～至到]\s*([0-9]{1,2})[:：]([0-9]{2})`)
	analysisRelativeDayDianRangePattern  = regexp.MustCompile(`(今天|今日|昨天|昨日|前天)\s*(?:的|在|从)?\s*([0-9]{1,2})\s*点\s*(?:(半)|([0-9]{1,2})\s*分?)?\s*[-–—~～至到]\s*([0-9]{1,2})\s*点\s*(?:(半)|([0-9]{1,2})\s*分?)?`)
	analysisTimeRangeColonPattern        = regexp.MustCompile(`([0-9]{1,2})[:：]([0-9]{2})\s*[-–—~～至到]\s*([0-9]{1,2})[:：]([0-9]{2})`)
	analysisTimeRangeDianPattern         = regexp.MustCompile(`([0-9]{1,2})\s*点\s*(?:(半)|([0-9]{1,2})\s*分?)?\s*[-–—~～至到]\s*([0-9]{1,2})\s*点\s*(?:(半)|([0-9]{1,2})\s*分?)?`)
	analysisTodayMorningPattern          = regexp.MustCompile(`今早|今晨|今天早晨|今日早晨`)
	analysisLastNightPattern             = regexp.MustCompile(`昨天晚上|昨晚|昨夜`)
	analysisYesterdayPattern             = regexp.MustCompile(`昨天|昨日`)
	analysisTodayPattern                 = regexp.MustCompile(`今天|今日`)
	analysisDayBeforeYesterdayPattern    = regexp.MustCompile(`前天`)
)

// parseAnalysisNumber 解析阿拉伯数字或常见中文数字（一～九百九十九、两）。
func parseAnalysisNumber(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(raw); err == nil {
		return n, n > 0
	}
	digits := map[rune]int{
		'零': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4,
		'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	}
	total, current := 0, 0
	seen := false
	for _, r := range raw {
		if r == '十' {
			if current == 0 {
				current = 1
			}
			total += current * 10
			current = 0
			seen = true
			continue
		}
		if r == '百' {
			if current == 0 {
				return 0, false
			}
			total += current * 100
			current = 0
			seen = true
			continue
		}
		value, ok := digits[r]
		if !ok {
			return 0, false
		}
		current = value
		seen = true
	}
	total += current
	if !seen || total <= 0 {
		return 0, false
	}
	return total, true
}

func analysisDurationUnitSeconds(unit string) (int64, bool) {
	switch unit {
	case "分钟", "分":
		return 60, true
	case "小时", "个小时", "钟头":
		return 3600, true
	case "天", "日":
		return 24 * 3600, true
	case "周", "星期":
		return 7 * 24 * 3600, true
	case "个月", "月":
		return 30 * 24 * 3600, true
	default:
		return 0, false
	}
}

// parseQuestionAnalysisWindow 用固定规则识别常见中文时间说法，不依赖模型心算。
func parseQuestionAnalysisWindow(question string, now time.Time, loc *time.Location) (AnalysisWindow, bool) {
	question = strings.TrimSpace(question)
	if question == "" {
		return AnalysisWindow{}, false
	}
	localNow := now.In(loc)

	// 1. 最近 N 分钟/小时/天/周（支持中文数字）与「半小时」。
	if match := analysisRecentPattern.FindStringSubmatch(question); len(match) == 3 {
		if n, ok := parseAnalysisNumber(match[1]); ok {
			if unitSeconds, ok := analysisDurationUnitSeconds(match[2]); ok {
				to := localNow.Unix()
				from := to - int64(n)*unitSeconds
				if from < 0 {
					from = 0
				}
				if w, ok := finalizeQuestionWindow(from, to, localNow, loc); ok {
					return w, true
				}
			}
		}
	}
	if analysisHalfHourPattern.MatchString(question) {
		to := localNow.Unix()
		from := to - 30*60
		if from < 0 {
			from = 0
		}
		if w, ok := finalizeQuestionWindow(from, to, localNow, loc); ok {
			return w, true
		}
	}

	// 1b. 完整日期时间跨天范围：YYYY-MM-DD HH:MM–YYYY-MM-DD HH:MM。
	if match := analysisFullDateTimeRangePattern.FindStringSubmatch(question); len(match) == 11 {
		y1, e1 := strconv.Atoi(match[1])
		m1, e2 := strconv.Atoi(match[2])
		d1, e3 := strconv.Atoi(match[3])
		h1, e4 := strconv.Atoi(match[4])
		min1, e5 := strconv.Atoi(match[5])
		y2, e6 := strconv.Atoi(match[6])
		m2, e7 := strconv.Atoi(match[7])
		d2, e8 := strconv.Atoi(match[8])
		h2, e9 := strconv.Atoi(match[9])
		min2, e10 := strconv.Atoi(match[10])
		valid := e1 == nil && e2 == nil && e3 == nil && e4 == nil && e5 == nil &&
			e6 == nil && e7 == nil && e8 == nil && e9 == nil && e10 == nil &&
			h1 >= 0 && h1 <= 23 && h2 >= 0 && h2 <= 23 &&
			min1 >= 0 && min1 <= 59 && min2 >= 0 && min2 <= 59
		if valid {
			from := time.Date(y1, time.Month(m1), d1, h1, min1, 0, 0, loc)
			to := time.Date(y2, time.Month(m2), d2, h2, min2, 0, 0, loc)
			valid = from.Year() == y1 && int(from.Month()) == m1 && from.Day() == d1 &&
				to.Year() == y2 && int(to.Month()) == m2 && to.Day() == d2
			if valid {
				if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), localNow, loc); ok {
					return w, true
				}
			}
		}
	}

	// 2. 完整日期（YYYY-MM-DD / YYYY年M月D日），可跟时段或时间段。
	if idx := analysisFullDatePattern.FindStringSubmatchIndex(question); idx != nil {
		match := analysisFullDatePattern.FindStringSubmatch(question)
		year, errY := strconv.Atoi(match[1])
		month, errM := strconv.Atoi(match[2])
		day, errD := strconv.Atoi(match[3])
		if errY == nil && errM == nil && errD == nil {
			if w, ok := analysisWindowFromDateParts(year, month, day, question[idx[1]:], localNow, loc); ok {
				return w, true
			}
		}
	}

	// 3. 中文月日（M月D日/号）与数字月日（M-D、M/D），年份取最近的过去。
	if idx := analysisMonthDayPattern.FindStringSubmatchIndex(question); idx != nil {
		match := analysisMonthDayPattern.FindStringSubmatch(question)
		month, errM := strconv.Atoi(match[1])
		day, errD := strconv.Atoi(match[2])
		if errM == nil && errD == nil {
			year := localNow.Year()
			dayStart := time.Date(year, time.Month(month), day, 0, 0, 0, 0, loc)
			if dayStart.After(localNow) {
				year--
			}
			if w, ok := analysisWindowFromDateParts(year, month, day, question[idx[1]:], localNow, loc); ok {
				return w, true
			}
		}
	}
	if idx := analysisNumericMonthDayPattern.FindStringSubmatchIndex(question); idx != nil {
		match := analysisNumericMonthDayPattern.FindStringSubmatch(question)
		month, errM := strconv.Atoi(match[1])
		day, errD := strconv.Atoi(match[2])
		end := idx[5]
		rest := question[end:]
		invalidTail := false
		if rest != "" {
			switch rest[0] {
			case '-', '/':
				invalidTail = true
			default:
				if rest[0] >= '0' && rest[0] <= '9' || rest[0] >= 'A' && rest[0] <= 'Z' || rest[0] >= 'a' && rest[0] <= 'z' {
					invalidTail = true
				}
			}
		}
		if !invalidTail && errM == nil && errD == nil {
			if strings.HasPrefix(rest, "日") || strings.HasPrefix(rest, "号") {
				_, size := firstUTF8Rune(rest)
				rest = rest[size:]
			}
			year := localNow.Year()
			dayStart := time.Date(year, time.Month(month), day, 0, 0, 0, 0, loc)
			if dayStart.After(localNow) {
				year--
			}
			if w, ok := analysisWindowFromDateParts(year, month, day, rest, localNow, loc); ok {
				return w, true
			}
		}
	}

	// 3b. 今早 = 今天 06:00–12:00。
	if analysisTodayMorningPattern.MatchString(question) {
		dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		if from, to, ok := analysisPeriodRange(dayStart, "早上"); ok {
			if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), localNow, loc); ok {
				return w, true
			}
		}
	}

	// 3c. 相对日期 + 时间段（昨天 14:00-16:00 / 前天 14点到16点）。
	if match := analysisRelativeDayColonRangePattern.FindStringSubmatch(question); len(match) == 6 {
		offset, okDay := analysisRelativeDayOffset(match[1])
		fromHour, ok1 := parseAnalysisHour(match[2])
		fromMin, ok2 := parseMinuteField("", match[3])
		toHour, ok3 := parseAnalysisHour(match[4])
		toMin, ok4 := parseMinuteField("", match[5])
		if okDay && ok1 && ok2 && ok3 && ok4 {
			base := localNow.AddDate(0, 0, offset)
			dayStart := time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, loc)
			from, to := analysisDayTimeRange(dayStart, fromHour, fromMin, toHour, toMin)
			if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), localNow, loc); ok {
				return w, true
			}
		}
	}
	if match := analysisRelativeDayDianRangePattern.FindStringSubmatch(question); len(match) == 8 {
		offset, okDay := analysisRelativeDayOffset(match[1])
		fromHour, ok1 := parseAnalysisHour(match[2])
		fromMin, ok2 := parseMinuteField(match[3], match[4])
		toHour, ok3 := parseAnalysisHour(match[5])
		toMin, ok4 := parseMinuteField(match[6], match[7])
		if okDay && ok1 && ok2 && ok3 && ok4 {
			base := localNow.AddDate(0, 0, offset)
			dayStart := time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, loc)
			from, to := analysisDayTimeRange(dayStart, fromHour, fromMin, toHour, toMin)
			if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), localNow, loc); ok {
				return w, true
			}
		}
	}

	// 4. 昨晚：前一天 18:00 到当天 06:00（优先于「昨天晚上」的通用相对时段匹配）。
	if analysisLastNightPattern.MatchString(question) {
		yesterday := localNow.AddDate(0, 0, -1)
		from := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 18, 0, 0, 0, loc)
		to := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 6, 0, 0, 0, loc)
		if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), localNow, loc); ok {
			return w, true
		}
	}

	// 5. 相对日期 + 时段（今天早上 / 昨天下午 / 今天晚上）。
	if match := analysisRelativeDayPeriodPattern.FindStringSubmatch(question); len(match) == 3 {
		dayOffset := 0
		switch match[1] {
		case "昨天", "昨日":
			dayOffset = -1
		case "前天":
			dayOffset = -2
		}
		base := localNow.AddDate(0, 0, dayOffset)
		dayStart := time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, loc)
		if from, to, ok := analysisPeriodRange(dayStart, match[2]); ok {
			if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), localNow, loc); ok {
				return w, true
			}
		}
	}

	// 6. 仅时间段（14:00–16:00 / 14点到16点）：当天该时段，结束时间已过则取前一天。
	if match := analysisTimeRangeColonPattern.FindStringSubmatch(question); len(match) == 5 {
		fromHour, ok1 := parseAnalysisHour(match[1])
		fromMin, ok2 := parseMinuteField("", match[2])
		toHour, ok3 := parseAnalysisHour(match[3])
		toMin, ok4 := parseMinuteField("", match[4])
		if ok1 && ok2 && ok3 && ok4 {
			dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
			from, to := analysisDayTimeRange(dayStart, fromHour, fromMin, toHour, toMin)
			if to.After(localNow) {
				from = from.AddDate(0, 0, -1)
				to = to.AddDate(0, 0, -1)
			}
			if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), localNow, loc); ok {
				return w, true
			}
		}
	}
	if match := analysisTimeRangeDianPattern.FindStringSubmatch(question); len(match) == 7 {
		fromHour, ok1 := parseAnalysisHour(match[1])
		fromMin, ok2 := parseMinuteField(match[2], match[3])
		toHour, ok3 := parseAnalysisHour(match[4])
		toMin, ok4 := parseMinuteField(match[5], match[6])
		if ok1 && ok2 && ok3 && ok4 {
			dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
			from, to := analysisDayTimeRange(dayStart, fromHour, fromMin, toHour, toMin)
			if to.After(localNow) {
				from = from.AddDate(0, 0, -1)
				to = to.AddDate(0, 0, -1)
			}
			if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), localNow, loc); ok {
				return w, true
			}
		}
	}

	// 7. 单独日期词（昨天 / 今天 / 前天）。
	if analysisYesterdayPattern.MatchString(question) {
		yesterday := localNow.AddDate(0, 0, -1)
		from := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, loc)
		to := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), localNow, loc); ok {
			return w, true
		}
	}
	if analysisDayBeforeYesterdayPattern.MatchString(question) {
		beforeYesterday := localNow.AddDate(0, 0, -2)
		yesterday := localNow.AddDate(0, 0, -1)
		from := time.Date(beforeYesterday.Year(), beforeYesterday.Month(), beforeYesterday.Day(), 0, 0, 0, 0, loc)
		to := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, loc)
		if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), localNow, loc); ok {
			return w, true
		}
	}
	if analysisTodayPattern.MatchString(question) {
		dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		if w, ok := finalizeQuestionWindow(dayStart.Unix(), localNow.Unix(), localNow, loc); ok {
			return w, true
		}
	}
	return AnalysisWindow{}, false
}

// analysisWindowFromDateParts 根据完整/月日日期及其后紧邻的时段/时间段生成窗口。
func analysisWindowFromDateParts(year, month, day int, rest string, now time.Time, loc *time.Location) (AnalysisWindow, bool) {
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return AnalysisWindow{}, false
	}
	dayStart := time.Date(year, time.Month(month), day, 0, 0, 0, 0, loc)
	if dayStart.Year() != year || int(dayStart.Month()) != month || dayStart.Day() != day {
		return AnalysisWindow{}, false
	}
	if match := analysisRangeAfterDateColonPattern.FindStringSubmatch(rest); len(match) == 5 {
		fromHour, ok1 := parseAnalysisHour(match[1])
		fromMin, ok2 := parseMinuteField("", match[2])
		toHour, ok3 := parseAnalysisHour(match[3])
		toMin, ok4 := parseMinuteField("", match[4])
		if ok1 && ok2 && ok3 && ok4 {
			from, to := analysisDayTimeRange(dayStart, fromHour, fromMin, toHour, toMin)
			if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), now, loc); ok {
				return w, true
			}
			return AnalysisWindow{}, false
		}
	}
	if match := analysisRangeAfterDateDianPattern.FindStringSubmatch(rest); len(match) == 7 {
		fromHour, ok1 := parseAnalysisHour(match[1])
		fromMin, ok2 := parseMinuteField(match[2], match[3])
		toHour, ok3 := parseAnalysisHour(match[4])
		toMin, ok4 := parseMinuteField(match[5], match[6])
		if ok1 && ok2 && ok3 && ok4 {
			from, to := analysisDayTimeRange(dayStart, fromHour, fromMin, toHour, toMin)
			if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), now, loc); ok {
				return w, true
			}
			return AnalysisWindow{}, false
		}
	}
	if match := analysisPeriodAfterDatePattern.FindStringSubmatch(rest); len(match) == 2 {
		if from, to, ok := analysisPeriodRange(dayStart, match[1]); ok {
			if w, ok := finalizeQuestionWindow(from.Unix(), to.Unix(), now, loc); ok {
				return w, true
			}
		}
		return AnalysisWindow{}, false
	}
	// 只有日期：整天窗口。
	if w, ok := finalizeQuestionWindow(dayStart.Unix(), dayStart.Add(24*time.Hour).Unix(), now, loc); ok {
		return w, true
	}
	return AnalysisWindow{}, false
}

func analysisRelativeDayOffset(day string) (int, bool) {
	switch day {
	case "今天", "今日":
		return 0, true
	case "昨天", "昨日":
		return -1, true
	case "前天":
		return -2, true
	default:
		return 0, false
	}
}

func parseAnalysisHour(raw string) (int, bool) {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 0 || value > 23 {
		return 0, false
	}
	return value, true
}

func parseMinuteField(half, digits string) (int, bool) {
	if strings.TrimSpace(half) != "" {
		return 30, true
	}
	digits = strings.TrimSpace(digits)
	if digits == "" {
		return 0, true
	}
	value, err := strconv.Atoi(digits)
	if err != nil || value < 0 || value > 59 {
		return 0, false
	}
	return value, true
}

func analysisDayTimeRange(dayStart time.Time, fromHour, fromMin, toHour, toMin int) (time.Time, time.Time) {
	from := dayStart.Add(time.Duration(fromHour)*time.Hour + time.Duration(fromMin)*time.Minute)
	to := dayStart.Add(time.Duration(toHour)*time.Hour + time.Duration(toMin)*time.Minute)
	if !to.After(from) {
		to = to.Add(24 * time.Hour)
	}
	return from, to
}

func firstUTF8Rune(value string) (rune, int) {
	if value == "" {
		return 0, 0
	}
	for _, r := range value {
		return r, len(string(r))
	}
	return 0, 0
}

func analysisPeriodRange(dayStart time.Time, period string) (time.Time, time.Time, bool) {
	var fromHour, toHour int
	switch period {
	case "凌晨":
		fromHour, toHour = 0, 6
	case "早上", "上午":
		fromHour, toHour = 6, 12
	case "中午":
		fromHour, toHour = 12, 14
	case "下午":
		fromHour, toHour = 12, 18
	case "傍晚":
		fromHour, toHour = 17, 21
	case "晚上", "晚间", "夜间":
		fromHour, toHour = 18, 24
	default:
		return time.Time{}, time.Time{}, false
	}
	return dayStart.Add(time.Duration(fromHour) * time.Hour),
		dayStart.Add(time.Duration(toHour) * time.Hour), true
}

// finalizeQuestionWindow 把结束时间截到现在，并按 30 天上限截断。
