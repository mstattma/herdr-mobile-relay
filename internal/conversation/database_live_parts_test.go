package conversation

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestDatabaseLiveOpenCodeSplitParts(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		t.Run(fmt.Sprintf("mixed_%t", mixed), func(t *testing.T) {
			root := t.TempDir()
			database := filepath.Join(root, "opencode.db")
			data, tail := `{"content":[]}`, ""
			if mixed {
				data, tail = `{"content":[{"type":"text","text":"inline tail"}]}`, "\ninline tail"
			}
			createOpenCodeFixture(t, database, openCodeV2Schema+openCodePartsSchema+
				`CREATE INDEX session_part_session_message_idx ON session_part(session_id,message_id,ordinal);`+
				`INSERT INTO session_v2(id,directory,title) VALUES('ses_liveparts','/fixture','Live parts');`+
				openCodeV2Message("m1", "ses_liveparts", "user", 1, 1, `{"text":"question"}`)+
				openCodeV2Message("m2", "ses_liveparts", "assistant", 2, 2, data)+
				openCodeV2Message("m3", "ses_liveparts", "assistant", 3, 3, `{"content":[]}`)+`
INSERT INTO session_part(message_id,session_id,ordinal,type,data) VALUES
('m2','ses_liveparts',9,'text','{"type":"text","text":"last"}'),
('m2','ses_liveparts',1,'text','{"type":"text","text":"first"}'),
('m2','ses_liveparts',4,'tool','{"type":"tool","id":"call_example","name":"shell","state":{"status":"completed","input":{"command":"true"},"content":[{"type":"text","text":"output"}]}}'),
('m2','ses_other',10,'text','{"type":"text","text":"OTHER_SESSION"}'),
('m1','ses_liveparts',0,'text','{"type":"text","text":"NOT_ASSISTANT"}'),
('m3','ses_liveparts',0,'reasoning','{"type":"reasoning","text":"HIDDEN_REASONING"}');`)
			reader := openCodeFixtureReader(t, root)
			browser := newTestBrowser(t, reader, DefaultBrowserOptions())
			watch := browser.NewDatabaseWatch(BrowseScope{Provider: "opencode", SessionID: "ses_liveparts"})
			page, reset := watch.Refresh(t.Context())
			if reset || page.State != BrowseReady || len(page.Entries) != 2 || page.Entries[0].Text != "question" || page.Entries[1].Text != "first\nlast"+tail {
				t.Fatalf("initial split snapshot: reset=%v page=%+v", reset, page)
			}
			initialHash := databaseEntryHash(page.Entries[1])
			unchanged := func() {
				t.Helper()
				for range 2 {
					page, reset := watch.Refresh(t.Context())
					if reset || page.State != BrowseReady || len(page.Entries) != 0 || len(page.RecordedEdits) != 0 || watch.NeedsReset() {
						t.Fatalf("unchanged split history: reset=%v page=%+v", reset, page)
					}
				}
			}
			unchanged()
			if watch.loaded["m2"] != initialHash {
				t.Fatal("live projection differs from the snapshot")
			}
			watermark := watch.watermark
			// Neither the message row nor the high-water mark changes during streaming.
			execTestSQL(t, database, `UPDATE session_part SET data='{"type":"text","text":"updated"}' WHERE message_id='m2' AND ordinal=9;`)
			page, reset = watch.Refresh(t.Context())
			if reset || len(page.Entries) != 1 || page.Entries[0].ID != "m2" || page.Entries[0].Text != "first\nupdated"+tail || !page.RecordedEdits["m2"] || watch.watermark != watermark {
				t.Fatalf("part-only edit: reset=%v page=%+v", reset, page)
			}
			tools := page.Entries[0].Tools
			if len(tools) != 1 || tools[0].ID != "call_example" || tools[0].Output != "output" || tools[0].State != "completed" {
				t.Fatalf("split tool lost on refresh: %+v", tools)
			}
			unchanged()
			execTestSQL(t, database, `INSERT INTO session_part(message_id,session_id,ordinal,type,data) VALUES('m3','ses_liveparts',1,'text','{"type":"text","text":"newly visible"}');`)
			page, reset = watch.Refresh(t.Context())
			if reset || len(page.Entries) != 1 || page.Entries[0].ID != "m3" || page.Entries[0].Text != "newly visible" || page.RecordedEdits["m3"] || watch.watermark != watermark {
				t.Fatalf("part-only pending completion: reset=%v page=%+v", reset, page)
			}
			unchanged()
			execTestSQL(t, database, openCodeV2Message("m4", "ses_liveparts", "assistant", 4, 4, `{"content":[]}`)+`
INSERT INTO session_part(message_id,session_id,ordinal,type,data) VALUES('m4','ses_liveparts',0,'text','{"type":"text","text":"appended"}');`)
			page, reset = watch.Refresh(t.Context())
			if reset || len(page.Entries) != 1 || page.Entries[0].ID != "m4" || page.Entries[0].Text != "appended" || page.RecordedEdits["m4"] {
				t.Fatalf("split message append: reset=%v page=%+v", reset, page)
			}
			unchanged()
		})
	}
}

func TestDatabaseLiveOpenCodeSplitPartBounds(t *testing.T) {
	for _, test := range []struct {
		name   string
		schema string
		count  int
		code   string
	}{
		{"part limit", openCodePartsSchema, databaseLiveParts + 1, "output_limit"},
		{"missing index", strings.Replace(openCodePartsSchema, ",PRIMARY KEY(message_id,ordinal)", "", 1), 1, "query_failed"},
		{"unordered index", strings.Replace(openCodePartsSchema, "PRIMARY KEY(message_id,ordinal)", "PRIMARY KEY(message_id,data)", 1), 1, "query_failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			database := filepath.Join(root, "opencode.db")
			createOpenCodeFixture(t, database, openCodeV2Schema+test.schema+
				`INSERT INTO session_v2(id,directory,title) VALUES('ses_liveparts','/fixture','Live parts');`+
				openCodeV2Message("m1", "ses_liveparts", "assistant", 1, 1, `{"content":[]}`)+fmt.Sprintf(`
WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<%d)
INSERT INTO session_part(message_id,session_id,ordinal,type,data)
SELECT 'm1','ses_liveparts',i,'text','{"type":"text","text":"seed"}' FROM n;`, test.count))
			browser := newTestBrowser(t, openCodeFixtureReader(t, root), DefaultBrowserOptions())
			watch := browser.NewDatabaseWatch(BrowseScope{Provider: "opencode", SessionID: "ses_liveparts"})
			page, reset := watch.Refresh(t.Context())
			if reset || page.State != BrowseReady || len(page.Entries) != 1 {
				t.Fatalf("initial snapshot: reset=%v page=%+v", reset, page)
			}
			if _, _, code := watch.entries(t.Context()); code != test.code {
				t.Fatalf("bounded read = %q, want %q", code, test.code)
			}
			if _, reset := watch.Refresh(t.Context()); !reset {
				t.Fatal("unsafe live read did not request a fresh snapshot")
			}
			if _, reset := watch.Refresh(t.Context()); reset {
				t.Fatal("suspended live read repeatedly requested a reset")
			}
		})
	}
}
