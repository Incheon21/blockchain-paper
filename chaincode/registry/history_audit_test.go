package registry

import (
	"testing"
	"time"
)

const time1h = time.Hour

func TestGetDiplomaHistory(t *testing.T) {
	e := newEnv(t)
	e.issue("d1", digestOf("a"), "NIM-1")
	e.now = e.now.Add(time.Hour)
	if _, err := e.replace("d1", "d2", digestOf("b"), "NIM-1"); err != nil {
		t.Fatal(err)
	}
	h, err := e.c.GetDiplomaHistory(e.ctx(itb, "reader"), itb, "d1")
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 2 || h[0].Status != "ACTIVE" || h[0].Version != 1 || h[0].Timestamp != "2026-12-01T10:00:00Z" ||
		h[1].Status != "SUPERSEDED" || h[1].Timestamp != "2026-12-01T11:00:00Z" || h[0].TxID == h[1].TxID || h[0].IsDelete {
		t.Fatalf("history: %+v", h)
	}
	h2, _ := e.c.GetDiplomaHistory(e.ctx(itb, "reader"), itb, "d2")
	if len(h2) != 1 || h2[0].Version != 2 {
		t.Fatalf("history of d2: %+v", h2)
	}
	_, err = e.c.GetDiplomaHistory(e.ctx(itb, "reader"), itb, "missing")
	wantCode(t, err, CodeNotFound)
	_, err = e.c.GetDiplomaHistory(e.ctx(itb, "reader"), itb, "../x")
	wantCode(t, err, CodeBadArgument)
}

func TestAnchorAuditLogIsSequentialAndAppendOnly(t *testing.T) {
	e := newEnv(t)
	empty, err := e.c.ReadAuditAnchors(e.ctx(itb, "reader"))
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty: %+v, %v", empty, err)
	}
	ctx := e.ctx(RegulatorMSP, RoleGovernanceAdmin)
	a1, err := e.c.AnchorAuditLog(ctx, digestOf("a"), 10)
	if err != nil || a1.Seq != 1 || a1.Count != 10 || a1.HeadHash != digestOf("a") {
		t.Fatalf("a1: %+v, %v", a1, err)
	}
	if evs := events(ctx); len(evs) != 1 || evs[0].name != "AuditAnchored" ||
		string(evs[0].payload) != `{"seq":1,"headHash":"`+digestOf("a")+`","count":10}` {
		t.Fatalf("events: %+v", evs)
	}
	e.now = e.now.Add(time.Hour)
	a2, err := e.c.AnchorAuditLog(e.ctx(RegulatorMSP, RoleGovernanceAdmin), digestOf("b"), 25)
	if err != nil || a2.Seq != 2 {
		t.Fatalf("a2: %+v, %v", a2, err)
	}
	for i := 3; i <= 12; i++ { // crosses a digit boundary: ordering must stay numeric
		if _, err := e.c.AnchorAuditLog(e.ctx(RegulatorMSP, RoleGovernanceAdmin), digestOf("c"), 30+i); err != nil {
			t.Fatal(err)
		}
	}
	all, err := e.c.ReadAuditAnchors(e.ctx(itb, "reader"))
	if err != nil || len(all) != 12 {
		t.Fatalf("anchors: %d, %v", len(all), err)
	}
	for i, a := range all {
		if a.Seq != i+1 {
			t.Fatalf("anchor %d has seq %d", i, a.Seq)
		}
	}
	if all[0].HeadHash != digestOf("a") || all[1].AnchoredAt != "2026-12-01T11:00:00Z" {
		t.Fatalf("earlier anchors changed: %+v %+v", all[0], all[1])
	}
	for _, tc := range []struct {
		hash  string
		count int
	}{{"nothex", 1}, {digestOf("A"), 1}, {digestOf("a"), -1}} {
		before := e.snapshot()
		_, err := e.c.AnchorAuditLog(e.ctx(RegulatorMSP, RoleGovernanceAdmin), tc.hash, tc.count)
		wantCode(t, err, CodeBadArgument)
		if !sameState(before, e.snapshot()) {
			t.Fatal("rejected anchor wrote state")
		}
	}
}
