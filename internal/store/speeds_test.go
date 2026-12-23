package store

import (
	"slices"
	"testing"
)

// TestModelDecodes: a model's decodes come newest first, at most n of them, from its own box and
// model alone. A row from before the box was created, a failed call, a test row, a row without a
// completion count or a first-token time, and one with no time after its first token are left out.
func TestModelDecodes(t *testing.T) {
	s, _ := openTest(t)
	ctx := t.Context()
	for _, q := range []string{
		`INSERT INTO boxes(name,created_at) VALUES('tower',100)`,
		`INSERT INTO usage(id,ts,box,key_id,model,completion_tokens,ttft_ms,duration_ms,status,test) VALUES
		 ('old',99,'tower','k','m',1,100,1100,200,0),
		 ('a',101,'tower','k','m',10,100,1100,200,0),
		 ('b',102,'tower','k','m',20,100,1100,200,0),
		 ('c',103,'tower','k','m',30,100,1100,200,0),
		 ('d',104,'tower','k','m',40,100,1100,200,0),
		 ('other-model',105,'tower','k','m2',50,100,1100,200,0),
		 ('other-box',105,'den','k','m',50,100,1100,200,0),
		 ('failed',105,'tower','k','m',50,100,1100,502,0),
		 ('test',105,'tower','k','m',50,100,1100,200,1),
		 ('no-usage',105,'tower','k','m',NULL,100,1100,200,0),
		 ('not-streamed',105,'tower','k','m',50,NULL,1100,200,0),
		 ('no-decode',105,'tower','k','m',50,1100,1100,200,0)`,
	} {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	ds, err := s.ModelDecodes(ctx, "tower", "m", 3)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Decode{{40, 1000}, {30, 1000}, {20, 1000}}; !slices.Equal(ds, want) {
		t.Errorf("decodes %v, want %v", ds, want)
	}
	if ds, err = s.ModelDecodes(ctx, "tower", "m", 50); err != nil || len(ds) != 4 {
		t.Errorf("all decodes %v, %v: want the 4 since the box was created", ds, err)
	}
}
