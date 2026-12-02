package influxdb

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/db/jsondocument"
)

type Database struct{ Name, ID, OrganizationID string }

// Schema discovery must include old and future shards. Both endpoints are
// explicit: Flux otherwise defaults stop to now, even with an explicit start.
// This is a schema range, not a guarantee that Flux reads every stored point:
// InfluxDB 2.7.12 clamps storage end to MaxNanoTime before subtracting one for
// an exclusive cursor end. Native value reads therefore omit MaxNanoTime,
// although schema index queries include its measurement, tags and fields.
const fluxSchemaTimeArguments = "start: time(v: -9223372036854775806), stop: time(v: 9223372036854775807)"

// Column retains tag/field roles and every observed field type. Time and tags
// are not advertised as a unique row identity; schema can vary across shards.
type Column struct {
	Name, Role string
	Types      []string
	FieldTypes []string
}

func (c *Client) Columns(ctx context.Context, database, measurement string) ([]Column, []Receipt, error) {
	return c.columns(ctx, database, measurement, c.config.Version == 2)
}
func (c *Client) columns(ctx context.Context, database, measurement string, flux bool) ([]Column, []Receipt, error) {
	if !validIdentity(database) || !validIdentity(measurement) {
		return nil, nil, ErrInvalid
	}
	columns := []Column{{Name: "time", Role: "time", Types: []string{"timestamp"}}}
	if flux {
		columns[0].Name = "_time"
	}
	indexes := map[string]int{columns[0].Name: 0}
	var receipts []Receipt
	add := func(name, role, kind string) error {
		if !validIdentity(name) || !validIdentity(kind) {
			return ErrProtocol
		}
		index, exists := indexes[name]
		if !exists {
			indexes[name] = len(columns)
			col := Column{Name: name, Role: role, Types: []string{kind}}
			if role == "field" {
				col.FieldTypes = []string{kind}
			}
			columns = append(columns, col)
			return nil
		}
		if role == "field" {
			found := false
			for _, t := range columns[index].FieldTypes {
				found = found || t == kind
			}
			if !found {
				columns[index].FieldTypes = append(columns[index].FieldTypes, kind)
			}
		}
		if columns[index].Role != role {
			columns[index].Role = "ambiguous"
		}
		for _, value := range columns[index].Types {
			if value == kind {
				return nil
			}
		}
		columns[index].Types = append(columns[index].Types, kind)
		return nil
	}
	for _, role := range []string{"tag", "field"} {
		if !flux {
			keyword, key := "TAG", "tagKey"
			if role == "field" {
				keyword, key = "FIELD", "fieldKey"
			}
			result, receipt, err := c.InfluxQL(ctx, database, "SHOW "+keyword+" KEYS FROM "+quoteIdentifier(measurement))
			receipts = append(receipts, receipt.Clone())
			if err != nil {
				return nil, receipts, err
			}
			for _, statement := range result.Statements {
				for _, series := range statement.Series {
					nameIndex, typeIndex := -1, -1
					for i, name := range series.Columns {
						if name == key {
							nameIndex = i
						}
						if name == "fieldType" {
							typeIndex = i
						}
					}
					if nameIndex < 0 || role == "field" && typeIndex < 0 {
						return nil, receipts, ErrProtocol
					}
					for _, row := range series.Values {
						var name string
						kind := "string"
						if json.Unmarshal(row[nameIndex], &name) != nil || role == "field" && json.Unmarshal(row[typeIndex], &kind) != nil {
							return nil, receipts, ErrProtocol
						}
						if err := add(name, role, kind); err != nil {
							return nil, receipts, err
						}
					}
				}
			}
		} else {
			function := "measurementTagKeys"
			if role == "field" {
				function = "measurementFieldKeys"
			}
			query := "import \"influxdata/influxdb/schema\"\nschema." + function + "(bucket: " + fluxString(database) + ", measurement: " + fluxString(measurement) + ", " + fluxSchemaTimeArguments + ")"
			result, receipt, err := c.Flux(ctx, query)
			receipts = append(receipts, receipt.Clone())
			if err != nil {
				return nil, receipts, err
			}
			for _, table := range result.Tables {
				index := -1
				for i, name := range table.Columns {
					if name == "_value" {
						index = i
					}
				}
				if index < 0 {
					return nil, receipts, ErrProtocol
				}
				for _, row := range table.Rows {
					name := row[index].Value
					if row[index].Null {
						return nil, receipts, ErrProtocol
					}
					if role == "tag" {
						switch name {
						case "_start", "_stop", "_time", "_value", "_field", "_measurement":
							continue
						}
					}
					kind := "field"
					if role == "tag" {
						kind = "string"
					}
					if err := add(name, role, kind); err != nil {
						return nil, receipts, err
					}
				}
			}
		}
		if len(columns) > ColumnLimit {
			return nil, receipts, ErrBounds
		}
	}
	return columns, receipts, nil
}

// Databases keeps every original page receipt. 1.x fallback is limited to an
// explicitly configured usable database after a completed server rejection.
func (c *Client) Databases(ctx context.Context) ([]Database, []Receipt, error) {
	if c.config.Version == 2 {
		return c.buckets(ctx)
	}
	result, receipt, err := c.InfluxQL(ctx, "", "SHOW DATABASES")
	receipts := []Receipt{receipt.Clone()}
	if err != nil {
		var httpError *HTTPError
		var queryError *QueryError
		if c.config.Database != "" && receipt.ResponseComplete && (errors.As(err, &httpError) || errors.As(err, &queryError)) {
			_, probe, probeErr := c.InfluxQL(ctx, c.config.Database, "SHOW MEASUREMENTS")
			receipts = append(receipts, probe.Clone())
			if probeErr == nil {
				return []Database{{Name: c.config.Database}}, receipts, nil
			}
		}
		return nil, receipts, err
	}
	names, err := stringColumn(result, "name")
	databases := make([]Database, len(names))
	for i, name := range names {
		databases[i].Name = name
	}
	return databases, receipts, err
}

func (c *Client) buckets(ctx context.Context) ([]Database, []Receipt, error) {
	if !c.request.TryLock() {
		return nil, nil, ErrBusy
	}
	defer c.request.Unlock()
	var databases []Database
	var receipts []Receipt
	totalBytes := 0
	seen := map[string]bool{}
	for offset := 0; offset < RowLimit; {
		params, _ := url.ParseQuery(c.config.URLParams)
		params.Set("org", c.config.Organization)
		params.Set("limit", "100")
		params.Set("offset", strconv.Itoa(offset))
		receipt, err := c.read(ctx, "GET", "/api/v2/buckets?"+params.Encode(), nil, "", "application/json")
		receipts = append(receipts, receipt.Clone())
		if err != nil {
			return nil, receipts, err
		}
		totalBytes += len(receipt.Body)
		if totalBytes > ResponseLimit {
			return nil, receipts, ErrBounds
		}
		var envelope struct {
			Buckets []struct {
				Name  string `json:"name"`
				ID    string `json:"id"`
				OrgID string `json:"orgID"`
			} `json:"buckets"`
		}
		if jsondocument.Decode(receipt.Body, &envelope, ResponseLimit) != nil || envelope.Buckets == nil {
			return nil, receipts, ErrProtocol
		}
		if len(envelope.Buckets) > 100 {
			return nil, receipts, ErrProtocol
		}
		for _, b := range envelope.Buckets {
			if !validIdentity(b.Name) || !validIdentity(b.ID) || !validIdentity(b.OrgID) || seen[b.ID] {
				return nil, receipts, ErrProtocol
			}
			seen[b.ID] = true
			databases = append(databases, Database{Name: b.Name, ID: b.ID, OrganizationID: b.OrgID})
		}
		if len(envelope.Buckets) < 100 {
			return databases, receipts, nil
		}
		offset += len(envelope.Buckets)
	}
	return nil, receipts, ErrBounds
}

func stringColumn(result InfluxQLResult, column string) ([]string, error) {
	names := []string{}
	seen := map[string]bool{}
	for _, statement := range result.Statements {
		for _, series := range statement.Series {
			index := -1
			for i, name := range series.Columns {
				if name == column {
					if index >= 0 {
						return nil, ErrProtocol
					}
					index = i
				}
			}
			if index < 0 {
				return nil, ErrProtocol
			}
			for _, row := range series.Values {
				var name string
				if json.Unmarshal(row[index], &name) != nil || !validIdentity(name) {
					return nil, ErrProtocol
				}
				if !seen[name] {
					names = append(names, name)
					seen[name] = true
				}
			}
		}
	}
	return names, nil
}

func quoteIdentifier(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", `\r`, "\n", `\n`).Replace(s) + `"`
}
func fluxString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "${", `\${`).Replace(s) + `"`
}

// Measurements uses explicit bucket/database identity. V2 schema queries span
// native time bounds rather than a recent, epoch-to-now or historical window.
func (c *Client) Measurements(ctx context.Context, database string) ([]string, Receipt, error) {
	if !validIdentity(database) {
		return nil, Receipt{}, ErrInvalid
	}
	if c.config.Version == 1 {
		result, receipt, err := c.InfluxQL(ctx, database, "SHOW MEASUREMENTS")
		if err != nil {
			return nil, receipt, err
		}
		names, err := stringColumn(result, "name")
		return names, receipt, err
	}
	result, receipt, err := c.Flux(ctx, "import \"influxdata/influxdb/schema\"\nschema.measurements(bucket: "+fluxString(database)+", "+fluxSchemaTimeArguments+")")
	if err != nil {
		return nil, receipt, err
	}
	names := []string{}
	seen := map[string]bool{}
	for _, table := range result.Tables {
		index := -1
		for i, name := range table.Columns {
			if name == "_value" {
				index = i
			}
		}
		if index < 0 {
			return nil, receipt, ErrProtocol
		}
		for _, row := range table.Rows {
			value := row[index]
			if value.Null || !validIdentity(value.Value) {
				return nil, receipt, ErrProtocol
			}
			if !seen[value.Value] {
				names = append(names, value.Value)
				seen[value.Value] = true
			}
		}
	}
	return names, receipt, nil
}
