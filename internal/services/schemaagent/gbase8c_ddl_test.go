package schemaagent

import (
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestGBase8cDefersWholeConstraintsOnly(t *testing.T) {
	o := contract.NamespaceRef{ProfileID: 1, Catalog: "db", Schema: `s"1`}.Object("table", "t")
	keys := []contract.StructureForeignKey{{Name: `f"k`}, {Name: "related"}}
	const first = `CONSTRAINT "f""k" FOREIGN KEY (x,y) REFERENCES t(a,b) ON DELETE SET NULL`
	const second = `CONSTRAINT related FOREIGN KEY (b) REFERENCES t(b)`
	const prefix = `SET search_path = "s""1";
CREATE TABLE t (
    a integer,
    b integer,
    x numeric(10,2),
    y text DEFAULT '), CONSTRAINT related FOREIGN KEY (b) REFERENCES t(b)'`
	const suffix = `,
    CHECK (x IN (1,2))
);
ALTER TABLE t ADD CONSTRAINT t_pkey PRIMARY KEY (a,b);
COMMENT ON TABLE t IS '), CONSTRAINT related FOREIGN KEY (b)';`
	source := prefix + ",\n    " + first + ",\n    " + second + suffix
	got, err := deferGBase8cReferences(source, o, keys)
	want := prefix + suffix + "\n" + `ALTER TABLE "s""1"."t" ADD ` + first + ";\n" + `ALTER TABLE "s""1"."t" ADD ` + second + ";"
	if err != nil || got != want {
		t.Fatalf("unexpected SQL %v: %s", err, got)
	}
	for _, bad := range []string{prefix + suffix, strings.Replace(source, first, second, 1), strings.TrimSuffix(source, ";"), source + "'"} {
		if partial, e := deferGBase8cReferences(bad, o, keys); e == nil || partial != "" {
			t.Fatalf("accepted inconsistent definition: %q", partial)
		}
	}
}
