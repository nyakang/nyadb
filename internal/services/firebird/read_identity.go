package firebird

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// Physical row identity is used only by original read/export snapshots. It does
// not enable editing or create synthetic SQL key columns. Temporary/external
// tables and views need their own native lifetime guarantees.
func (s *Session) readTokenAvailable(ctx context.Context, original *ManagedSession, t *contract.TableStructure) (bool, error) {
	if t.Object.Kind != "table" || len(dataKeys(t)) != 0 {
		return false, nil
	}
	rows, e := s.catalogRows(ctx, original, "SELECT RDB$RELATION_TYPE AS KIND FROM RDB$RELATIONS WHERE RDB$RELATION_NAME="+sqltext.Literal(t.Name))
	if e != nil {
		return false, e
	}
	if len(rows) != 1 {
		return false, connections.ErrNotFound
	}
	return rows[0].text("KIND") == "0", nil
}

func (s *Session) readTokenMAC(snapshot *contract.RowSnapshot, identity string) string {
	// Bind native address/version to this original structure, profile/session
	// scope and complete field fingerprints; the UI never interprets the token.
	raw, _ := json.Marshal(struct {
		Ref          contract.RowRef
		Metadata     string
		Columns      []string
		Fingerprints []*string
	}{snapshot.Ref, snapshot.Metadata, snapshot.Columns, snapshot.Fingerprints})
	mac := hmac.New(sha256.New, []byte(s.scope))
	mac.Write([]byte(identity))
	mac.Write([]byte{0})
	mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}
func (s *Session) readSnapshot(t *contract.TableStructure, fp []*string, key, version contract.Cell) (*contract.RowSnapshot, error) {
	if key.Kind != contract.Binary || len(key.Bytes) != 8 || key.Truncated || version.Kind != contract.Integer || version.Truncated {
		return nil, contract.ErrDataPage
	}
	n, e := strconv.ParseUint(version.Text, 10, 63)
	if e != nil || n == 0 || strconv.FormatUint(n, 10) != version.Text {
		return nil, contract.ErrDataPage
	}
	snapshot := &contract.RowSnapshot{Mode: "fingerprints", Metadata: s.metadataDigest(t), Fingerprints: fp, Ref: contract.RowRef{Object: t.Object, Database: t.Database, Table: t.Name}}
	for _, c := range t.Columns {
		snapshot.Columns = append(snapshot.Columns, c.Name)
	}
	token := "firebird-record-v1:" + hex.EncodeToString(key.Bytes) + ":" + version.Text
	snapshot.ReadToken = token + ":" + s.readTokenMAC(snapshot, token)
	return snapshot, nil
}
func (s *Session) exportOriginalWhere(t *contract.TableStructure, snapshot *contract.RowSnapshot, allowToken bool) (string, error) {
	if snapshot == nil || snapshot.ReadToken == "" {
		return s.originalWhere(t, snapshot)
	}
	ref := snapshot.Ref
	if !allowToken || snapshot.Mode != "fingerprints" || len(snapshot.Original) != 0 || ref.Object != t.Object || ref.Database != t.Database || ref.Table != t.Name || len(ref.Columns) != 0 || len(ref.Values) != 0 || len(ref.TypedValues) != 0 {
		return "", contract.ErrDataConflict
	}
	parts := strings.Split(snapshot.ReadToken, ":")
	if len(parts) != 4 || parts[0] != "firebird-record-v1" || len(parts[1]) != 16 || len(parts[3]) != 64 {
		return "", contract.ErrDataConflict
	}
	key, e := hex.DecodeString(parts[1])
	if e != nil || hex.EncodeToString(key) != parts[1] {
		return "", contract.ErrDataConflict
	}
	n, e := strconv.ParseUint(parts[2], 10, 63)
	if e != nil || n == 0 || strconv.FormatUint(n, 10) != parts[2] {
		return "", contract.ErrDataConflict
	}
	token := strings.Join(parts[:3], ":")
	if !hmac.Equal([]byte(parts[3]), []byte(s.readTokenMAC(snapshot, token))) {
		return "", contract.ErrDataConflict
	}
	where := "RDB$DB_KEY=X'" + parts[1] + "' AND RDB$RECORD_VERSION=" + parts[2]
	return s.originalFingerprintWhere(t, snapshot, where)
}
