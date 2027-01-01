package schemaagent

import "testing"

func TestHighGoReferencePreservesQuotedKeysAndActions(t *testing.T) {
	const target = `"target.schema"."owner""table"`
	const front = `FOREIGN KEY ("REFERENCES", "k,2") REFERENCES `
	const rest = `("a", b) MATCH FULL ON UPDATE CASCADE ON DELETE SET NULL DEFERRABLE INITIALLY DEFERRED`
	for _, old := range []string{`"owner""table"`, target, "x.y"} {
		body, err := highGoReference(front+old+rest, target)
		if err != nil || body != front+target+rest {
			t.Fatal(body, err)
		}
	}
	for _, broken := range []string{`CHECK ("REFERENCES" IS NOT NULL)`, front + `"a"`, front + "x.", front + "x.y.z(a)"} {
		if _, err := highGoReference(broken, target); err == nil {
			t.Fatalf("accepted %q", broken)
		}
	}
}
