package fofa

import (
	"testing"
	"time"
)

func TestNormalizeFieldList(t *testing.T) {
	fields := normalizeFieldList("host, port, city")
	if len(fields) != 3 {
		t.Fatalf("unexpected field count: %d", len(fields))
	}
	if fields[0] != "host" || fields[1] != "port" || fields[2] != "city" {
		t.Fatalf("unexpected fields: %#v", fields)
	}
}

func TestBuildBeforeQuery(t *testing.T) {
	query := buildBeforeQuery(`app="neo4j"`, "2023-08-05 00:00:00")
	want := `(app="neo4j") && before="2023-08-05 00:00:00"`
	if query != want {
		t.Fatalf("unexpected query: %s", query)
	}
}

func TestFormatSplitTime(t *testing.T) {
	got := formatSplitTime(time.Date(2026, 3, 23, 10, 20, 30, 0, time.FixedZone("CST", 8*3600)))
	if got != "2026-03-23 02:20:30" {
		t.Fatalf("unexpected time format: %s", got)
	}
}

func TestQueryContainsTimeRange(t *testing.T) {
	if !queryContainsTimeRange(`app="neo4j" && before="2024-01-01"`) {
		t.Fatalf("expected before query to be detected")
	}
	if !queryContainsTimeRange(`after = "2024-01-01" && app="neo4j"`) {
		t.Fatalf("expected after query to be detected")
	}
	if queryContainsTimeRange(`app="neo4j"`) {
		t.Fatalf("did not expect plain query to be detected")
	}
}
