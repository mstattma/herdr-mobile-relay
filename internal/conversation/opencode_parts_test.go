package conversation

import (
	"context"
	"path/filepath"
	"testing"
)

const openCodePartsSchema = `CREATE TABLE session_part(
message_id TEXT NOT NULL,session_id TEXT NOT NULL,ordinal INTEGER NOT NULL,
type TEXT NOT NULL,call_id TEXT,time_created INTEGER NOT NULL DEFAULT 0,
time_updated INTEGER NOT NULL DEFAULT 0,data TEXT NOT NULL,PRIMARY KEY(message_id,ordinal));`

func TestOpenCodeV2SplitPartsPagingAndMixedHistory(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "opencode.db")
	createOpenCodeFixture(t, database, openCodeV2Schema+openCodePartsSchema+
		`INSERT INTO session_v2(id,directory,title,agent) VALUES('ses_parts','/work','Parts','build');`+
		openCodeV2Message("m1", "ses_parts", "user", 1, 1, `{"text":"hello"}`)+
		openCodeV2Message("m2", "ses_parts", "assistant", 2, 2, `{"content":[{"type":"text","text":"inline history"}]}`)+
		openCodeV2Message("m3", "ses_parts", "assistant", 3, 3, `{"content":[]}`)+
		openCodeV2Message("m4", "ses_parts", "assistant", 4, 4, `{"content":[{"type":"text","text":"inline tail"}]}`)+
		openCodeV2Message("m5", "ses_parts", "idle", 5, 5, `{}`)+`
INSERT INTO session_part(message_id,session_id,ordinal,type,data) VALUES
('m3','ses_parts',5,'text','{"type":"text","text":"last"}'),
('m3','ses_parts',2,'tool','{"type":"tool","id":"call_example","name":"shell","state":{"status":"completed","input":{"command":"false"},"content":[{"type":"text","text":"output"}],"metadata":{"exit":1}}}'),
('m3','ses_parts',0,'reasoning','{"type":"reasoning","text":"HIDDEN_REASONING"}'),
('m3','ses_parts',1,'text','{"type":"text","text":"first"}'),
('m3','ses_other',99,'text','{"type":"text","text":"OTHER_SESSION"}'),
('m4','ses_parts',0,'text','{"type":"text","text":"split prefix"}');`)
	reader := openCodeFixtureReader(t, root)
	browser, err := NewBrowser(reader, t.TempDir(), DefaultBrowserOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer browser.Close()
	scope := BrowseScope{Provider: "opencode", CWD: "/work", SessionID: "ses_parts"}
	cursor := ""
	for index, want := range []struct{ id, text string }{
		{"m4", "split prefix\ninline tail"},
		{"m3", "first\nlast"},
		{"m2", "inline history"},
		{"m1", "hello"},
	} {
		page, err := browser.ReadPage(context.Background(), BrowseRequest{Scope: scope, Cursor: cursor, Limit: 1})
		if err != nil || !page.Available || len(page.Entries) != 1 || page.Diagnostics.CorruptRecords != 0 ||
			page.Entries[0].ID != want.id || page.Entries[0].Text != want.text || page.HasMore != (index < 3) || page.Total != nil {
			t.Fatalf("page %d = %#v, err = %v", index, page, err)
		}
		if want.id == "m3" {
			tools := page.Entries[0].Tools
			if len(tools) != 1 || tools[0].ID != "call_example" || tools[0].Output != "output" || !tools[0].Error {
				t.Fatalf("split tool = %+v", tools)
			}
		}
		cursor = page.NextCursor
	}
	// Only parts change while the message envelope stays empty: invalidate cached history.
	execTestSQL(t, database, `UPDATE session_part SET data='{"type":"text","text":"updated"}' WHERE message_id='m3' AND ordinal=5;`)
	result := reader.openCode.readContext(t.Context(), "ses_parts", "m4", 1)
	if result.Code != "" || result.Corrupt || len(result.Entries) != 1 || result.Entries[0].Text != "first\nupdated" {
		t.Fatalf("part update = %+v", result)
	}
	execTestSQL(t, database, `INSERT INTO session_part(message_id,session_id,ordinal,type,data) VALUES('m3','ses_parts',6,'text','not-json');`)
	result = reader.openCode.readContext(t.Context(), "ses_parts", "m4", 1)
	if result.Code != "" || !result.Corrupt || len(result.Entries) != 1 || result.Entries[0].Text != "first\nupdated" {
		t.Fatalf("corrupt part isolation = %+v", result)
	}
}

func TestOpenCodeV2PartsTableAddedAfterCachedInlineRead(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "opencode.db")
	createOpenCodeFixture(t, database, openCodeV2Schema+
		`INSERT INTO session_v2(id,directory,title,agent) VALUES('ses_parts','/work','Parts','build');`+
		openCodeV2Message("m1", "ses_parts", "assistant", 1, 1, `{"content":[{"type":"text","text":"inline"}]}`))
	reader := openCodeFixtureReader(t, root)
	before := reader.openCode.readContext(t.Context(), "ses_parts", "", 24)
	if before.Code != "" || len(before.Entries) != 1 || before.Entries[0].Text != "inline" {
		t.Fatalf("inline = %+v", before)
	}
	execTestSQL(t, database, openCodePartsSchema+`
UPDATE session_message SET data='{"content":[]}';
INSERT INTO session_part(message_id,session_id,ordinal,type,data) VALUES
('m1','ses_parts',0,'text','{"type":"text","text":"split"}');`)
	after := reader.openCode.readContext(t.Context(), "ses_parts", "", 24)
	if after.Code != "" || after.Corrupt || len(after.Entries) != 1 || after.Entries[0].Text != "split" {
		t.Fatalf("split = %+v", after)
	}
}
