// Copyright 2026 Woodpecker Authors
// SPDX-License-Identifier: Apache-2.0

package teamactivity

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestIncrementalCollectionReusesCacheAndDeduplicatesOverlap(t *testing.T) {
	until := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	var mergedAt = until.Add(-time.Hour)
	var commitPageCalls int
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pulls") {
			if r.URL.Query().Get("sort") != "updated" || r.URL.Query().Get("direction") != "desc" {
				t.Errorf("unexpected pull request ordering: %s", r.URL.RawQuery)
			}
			writeJSON(w, []any{map[string]any{
				"number": 42, "title": "Merged", "html_url": "https://example.test/pr/42",
				"updated_at": until.Format(time.RFC3339), "created_at": until.Add(-24 * time.Hour).Format(time.RFC3339),
				"merged_at": mergedAt.Format(time.RFC3339), "user": map[string]any{"id": 7, "login": "alice"},
			}})
			return
		}
		commitPageCalls++
		if r.URL.Query().Get("sha") != "main" || r.URL.Query().Get("since") == "" {
			t.Errorf("incremental commit query is missing branch/time cursor: %s", r.URL.RawQuery)
		}
		commits := []any{map[string]any{
			"sha": "same", "html_url": "https://example.test/commit/same",
			"author": map[string]any{"id": 7, "login": "alice"},
			"commit": map[string]any{"message": "Work", "author": map[string]any{"name": "Alice"}, "committer": map[string]any{"date": mergedAt.Format(time.RFC3339)}},
		}}
		if commitPageCalls >= 2 {
			commits = append(commits, map[string]any{
				"sha": "new", "html_url": "https://example.test/commit/new",
				"author": map[string]any{"id": 7, "login": "alice"},
				"commit": map[string]any{"message": "New work", "author": map[string]any{"name": "Alice"}, "committer": map[string]any{"date": until.Add(time.Hour).Format(time.RFC3339)}},
			})
		}
		writeJSON(w, commits)
	}))
	defer provider.Close()
	collector := Collector{BaseURL: provider.URL}
	cache, status := collector.CollectIncremental(context.Background(), testRepo(), RepositoryCache{}, until.Add(-ActivityRetention), until, false)
	if status.Status != "complete" || len(cache.Events) != 2 || cache.PullCursor != until || cache.CommitCursor != until {
		t.Fatalf("initial 90-day collection failed: status=%+v cache=%+v", status, cache)
	}
	requestsAfterInitial := commitPageCalls
	cache, _ = collector.CollectIncremental(context.Background(), testRepo(), cache, until.Add(-ActivityRetention), until.Add(time.Minute), false)
	if commitPageCalls != requestsAfterInitial {
		t.Fatal("ordinary page visits must reuse the fresh cached result")
	}
	nextUntil := until.Add(2 * time.Hour)
	cache, status = collector.CollectIncremental(context.Background(), testRepo(), cache, nextUntil.Add(-ActivityRetention), nextUntil, true)
	if status.Status != "complete" || len(cache.Events) != 3 {
		t.Fatalf("overlap should update incrementally and deduplicate IDs: status=%+v cache=%+v", status, cache)
	}
	if commitPageCalls != requestsAfterInitial+1 {
		t.Fatalf("expected one incremental commit page, got %d calls", commitPageCalls)
	}
}

func TestIncrementalFailureKeepsEndpointCursorAndRetriesFromSameWindow(t *testing.T) {
	until := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	pullCalls := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pulls") {
			pullCalls++
			if pullCalls == 1 {
				http.Error(w, "private provider error", http.StatusForbidden)
				return
			}
			writeJSON(w, []any{})
			return
		}
		writeJSON(w, []any{})
	}))
	defer provider.Close()
	collector := Collector{BaseURL: provider.URL}
	cache, status := collector.CollectIncremental(context.Background(), testRepo(), RepositoryCache{}, until.Add(-ActivityRetention), until, true)
	if status.Status != "partial" || !cache.PullCursor.IsZero() || cache.CommitCursor.IsZero() || len(cache.Issues) != 1 {
		t.Fatalf("failed PR scan must not advance its cursor or hide success of commits: status=%+v cache=%+v", status, cache)
	}
	cache, status = collector.CollectIncremental(context.Background(), testRepo(), cache, until.Add(-ActivityRetention), until.Add(time.Minute), true)
	if status.Status != "complete" || cache.PullCursor.IsZero() || pullCalls != 2 {
		t.Fatalf("failed scan was not retried from its saved window: status=%+v cache=%+v calls=%d", status, cache, pullCalls)
	}
}

func TestIncrementalScanLimitResumesSavedPageBeforeAdvancingCursor(t *testing.T) {
	until := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	pages := 0
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pulls") {
			pages++
			if pages <= IncrementalPageBudget {
				w.Header().Set("Link", `<https://example.test/page>; rel="next"`)
				writeJSON(w, []any{map[string]any{"number": pages, "updated_at": until.Format(time.RFC3339)}})
				return
			}
			if got := r.URL.Query().Get("page"); got != strconv.Itoa(IncrementalPageBudget+1) {
				t.Errorf("resumed scan started at page %s", got)
			}
			writeJSON(w, []any{})
			return
		}
		writeJSON(w, []any{})
	}))
	defer provider.Close()
	collector := Collector{BaseURL: provider.URL}
	cache, status := collector.CollectIncremental(context.Background(), testRepo(), RepositoryCache{}, until.Add(-ActivityRetention), until, true)
	if status.Status != "partial" || !cache.PullCursor.IsZero() || cache.PullScan == nil || cache.PullScan.NextPage != IncrementalPageBudget+1 {
		t.Fatalf("bounded scan must persist its continuation: status=%+v cache=%+v", status, cache)
	}
	cache, status = collector.CollectIncremental(context.Background(), testRepo(), cache, until.Add(-ActivityRetention), until.Add(time.Minute), true)
	if status.Status != "complete" || cache.PullScan != nil || cache.PullCursor != until || pages != IncrementalPageBudget+1 {
		t.Fatalf("continuation did not complete its original window: status=%+v cache=%+v pages=%d", status, cache, pages)
	}
}

func TestIncrementalReportEventsRemainInsideSelectedTimeWindow(t *testing.T) {
	cutoff := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	events := []Event{
		{ID: "old", RepoID: 1, OccurredAt: cutoff.Add(-time.Second)},
		{ID: "in", RepoID: 1, OccurredAt: cutoff.Add(time.Second)},
		{ID: "future", RepoID: 1, OccurredAt: cutoff.Add(24 * time.Hour)},
	}
	var body []byte
	body, _ = json.Marshal(events)
	var decoded []Event
	if err := json.Unmarshal(body, &decoded); err != nil || len(decoded) != 3 {
		t.Fatalf("cache event JSON round trip failed: err=%v events=%s", err, body)
	}
	filtered := EventsInWindow(decoded, cutoff, cutoff.Add(24*time.Hour))
	if len(filtered) != 1 || filtered[0].ID != "in" {
		t.Fatalf("cached event window included out-of-range events: %+v", filtered)
	}
}

func TestRepositoryCacheContainsNoProviderToken(t *testing.T) {
	cache := RepositoryCache{Events: []Event{{ID: "safe", Actor: "alice", Title: "change"}}, Issues: []string{"http_403"}}
	encoded, err := json.Marshal(cache)
	if err != nil || strings.Contains(string(encoded), "token") || strings.Contains(string(encoded), "email") {
		t.Fatalf("repository cache includes credential fields: %s err=%v", encoded, err)
	}
	if got := fmt.Sprint(cacheRepositoryStatus(testRepo(), cache).Status); got != "partial" {
		t.Fatalf("cache with missing cursors should not look complete: %s", got)
	}
}

func TestIncrementalPullScanRetainsOlderMergesUpdatedRecently(t *testing.T) {
	until := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	previous := until.Add(-time.Hour)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pulls") {
			writeJSON(w, []any{map[string]any{
				"number": 9, "title": "Old merge, newly updated metadata",
				"merged_at": until.Add(-30 * 24 * time.Hour), "updated_at": until.Add(-time.Minute), "created_at": until.Add(-31 * 24 * time.Hour),
				"user": map[string]any{"id": 7, "login": "alice"},
			}})
			return
		}
		writeJSON(w, []any{})
	}))
	defer provider.Close()
	cache := RepositoryCache{CommitCursor: previous, PullCursor: previous}
	cache, status := (Collector{BaseURL: provider.URL}).CollectIncremental(t.Context(), testRepo(), cache, until.Add(-ActivityRetention), until, true)
	if status.Status != "complete" || len(cache.Events) != 1 || cache.Events[0].ID != "1:pr:9" {
		t.Fatalf("recently updated historical PR was lost outside the incremental merge-time window: %+v", cache)
	}
}
