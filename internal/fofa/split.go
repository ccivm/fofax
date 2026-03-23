package fofa

import (
	"fmt"
	"strings"
	"time"
)

const (
	autoSplitTimeLayout = "2006-01-02 15:04:05"
)

var autoSplitMinTime = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)

func normalizeFieldList(fields string) []string {
	fieldList := make([]string, 0, 8)
	for _, field := range strings.Split(fields, ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		fieldList = append(fieldList, field)
	}
	return fieldList
}

func buildBeforeQuery(queryStr, beforeValue string) string {
	queryStr = strings.TrimSpace(queryStr)
	beforeValue = strings.TrimSpace(beforeValue)
	if queryStr == "" || beforeValue == "" {
		return queryStr
	}

	if strings.HasPrefix(queryStr, "(") && strings.HasSuffix(queryStr, ")") {
		return queryStr + fmt.Sprintf(` && before="%s"`, beforeValue)
	}
	return fmt.Sprintf(`(%s) && before="%s"`, queryStr, beforeValue)
}

func formatSplitTime(t time.Time) string {
	return t.UTC().Format(autoSplitTimeLayout)
}

func defaultSplitUpperBound(now time.Time) time.Time {
	return now.UTC().Add(24 * time.Hour).Truncate(time.Second)
}

func queryContainsTimeRange(queryStr string) bool {
	queryStr = strings.ToLower(queryStr)
	return strings.Contains(queryStr, `before="`) ||
		strings.Contains(queryStr, `before =`) ||
		strings.Contains(queryStr, `after="`) ||
		strings.Contains(queryStr, `after =`)
}
