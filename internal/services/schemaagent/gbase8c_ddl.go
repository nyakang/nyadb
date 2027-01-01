package schemaagent

import (
	"context"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

// JDBC reconstructs expression indexes as quoted identifiers and repeats
// the primary index. Use the native definition of the exact catalog OID.
func (s *Session) gbase8cDefinition(ctx context.Context, t *contract.TableStructure) error {
	o := t.Object
	sql := `SELECT pg_catalog.pg_get_tabledef(c.oid::regclass)
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname=` + pgText(o.Schema) + " AND c.relname=" + pgText(o.Name)
	set, err := s.dataQuery(ctx, sql, 1)
	if err != nil {
		return err
	}
	if len(set.Columns) != 1 || len(set.Rows) != 1 {
		return agentbridge.ErrProtocol
	}
	source := set.Rows[0][0]
	if source.Kind != contract.Text || source.Truncated || strings.TrimSpace(source.Text) == "" {
		return agentbridge.ErrProtocol
	}
	t.Definition = source.Text
	for _, fk := range t.ForeignKeys {
		if fk.ReferencedTable == o.Name && fk.ReferencedDatabase == o.Catalog+" / "+o.Schema {
			t.Definition, err = deferGBase8cReferences(source.Text, o, t.ForeignKeys)
			return err
		}
	}
	return nil
}

// pg_get_tabledef emits self-references inline but creates their target
// key later. Move complete table constraints after the server's statements.
// Token boundaries protect commas, parentheses and keywords inside defaults.
func deferGBase8cReferences(source string, o contract.ObjectRef, keys []contract.StructureForeignKey) (string, error) {
	ts, err := sqltext.OpenGaussTokens(source)
	if err != nil {
		return "", err
	}
	pending := map[string]bool{}
	for _, k := range keys {
		pending[k.Name] = true
	}
	var out, tail strings.Builder
	depth, start, offset := 0, 0, 0
	for i, tok := range ts {
		if tok.Quoted || tok.Comment {
			continue
		}
		switch tok.Text {
		case "(":
			depth++
			if depth == 1 {
				start = i + 1
			}
			continue
		case ")":
			depth--
			if depth != 0 {
				continue
			}
		case ",":
			if depth != 1 {
				continue
			}
		default:
			continue
		}
		part := ts[start:i]
		if start > 0 && ts[start-1].Text == "," && len(part) > 4 && sqltext.Word(part[0], "CONSTRAINT") && sqltext.Word(part[2], "FOREIGN") && sqltext.Word(part[3], "KEY") {
			name := part[1].Text
			if part[1].Quoted {
				name = strings.ReplaceAll(name[1:len(name)-1], `""`, `"`)
			}
			if !pending[name] {
				return "", agentbridge.ErrProtocol
			}
			delete(pending, name)
			out.WriteString(source[offset:ts[start-1].Start])
			offset = part[len(part)-1].End
			tail.WriteString("\nALTER TABLE " + quote(o.Schema) + "." + quote(o.Name) + " ADD " + source[part[0].Start:offset] + ";")
		}
		start = i + 1
		if depth == 0 {
			break
		}
	}
	if len(pending) != 0 || depth != 0 || !strings.HasSuffix(strings.TrimSpace(source), ";") {
		return "", agentbridge.ErrProtocol
	}
	out.WriteString(source[offset:])
	out.WriteString(tail.String())
	return out.String(), nil
}
