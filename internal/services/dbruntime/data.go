package dbruntime

import (
	"context"
	"errors"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"io"
	"reflect"
	"slices"
)

func mSessionData(s *session, r contract.DataRuntime) contract.DataRuntime {
	out := mSessionGraphData(s, r)
	out.CaptureKVKeyRead = s.captureDataKVKey(r)
	if r.ReserveDocument != nil {
		out.ReserveDocument = func(o contract.ObjectRef) (contract.DataDocumentLease, error) {
			if e := s.require(true, o.ProfileID); e != nil {
				return nil, e
			}
			l, e := r.ReserveDocument(o)
			if e != nil {
				if l != nil {
					_ = l.Close()
				}
				return nil, e
			}
			if l == nil {
				return nil, contract.ErrUnsupported
			}
			return &dataDocumentLease{session: s, raw: l}, nil
		}
	}
	out.DocumentImportModes = cloneColumns(r.DocumentImportModes)
	out.EditKinds = cloneColumns(r.EditKinds)
	out.PreviewEditKinds = cloneColumns(r.PreviewEditKinds)
	if r.MutationPresentation != nil {
		p := *r.MutationPresentation
		out.MutationPresentation = &p
	}
	if r.ReceiptPresentation != nil {
		p := *r.ReceiptPresentation
		out.ReceiptPresentation = &p
	}
	out.EditValueKinds = slices.Clone(r.EditValueKinds)
	out.ExportFormats = append([]string(nil), r.ExportFormats...)
	out.FilterColumns = cloneColumns(r.FilterColumns)
	out.SortColumns = cloneColumns(r.SortColumns)
	out.Transactions = sessionTransactions(s, r.Transactions)
	if r.Loader != nil {
		out.Loader = func(ctx context.Context, id int64, db, table string, offset int64, limit int) (*contract.DataPage, error) {
			if e := s.require(true, id); e != nil {
				return nil, e
			}
			return r.Loader(ctx, id, s.dataDatabase(db), table, offset, limit)
		}
	}
	if r.AdvancedLoader != nil {
		out.AdvancedLoader = func(ctx context.Context, id int64, db, table string, options contract.DataOptions) (*contract.DataPage, error) {
			if e := s.require(true, id); e != nil {
				return nil, e
			}
			if e := s.dataObject(id, db, table, options.Object); e != nil {
				return nil, e
			}
			return r.AdvancedLoader(ctx, id, s.dataDatabase(db), table, options)
		}
	}
	if r.Saver != nil {
		out.Saver = func(ctx context.Context, id int64, db, table string, edits []contract.DataEdit) (*contract.DataEditResult, error) {
			if e := s.require(r.Capabilities.EditableTables, id); e != nil {
				return nil, e
			}
			for _, edit := range edits {
				if edit.GraphEndpoints != nil {
					return nil, contract.ErrUnsupported
				}
				if edit.Original != nil {
					if e := s.dataObject(id, db, table, edit.Original.Ref.Object); e != nil {
						return nil, e
					}
				}
			}
			return r.Saver(ctx, id, s.dataDatabase(db), table, edits)
		}
	}
	if r.PreviewEdits != nil {
		out.PreviewEdits = func(ctx context.Context, id int64, db, table string, edits []contract.DataEdit) (contract.DataMutationPlan, error) {
			if e := s.require(r.Capabilities.EditableTables, id); e != nil {
				return nil, e
			}
			captured := contract.CloneDataMutationSnapshot(contract.DataMutationSnapshot{Edits: edits}).Edits
			for _, edit := range captured {
				if endpoint := edit.GraphEndpoints; endpoint != nil {
					if r.ReadGraphEndpoints == nil || edit.Kind != "insert" {
						return nil, contract.ErrUnsupported
					}
					if endpoint.Object.ProfileID != id || endpoint.Object.Kind != "relationship" {
						return nil, connections.ErrInvalid
					}
					if err := s.dataObject(id, db, table, endpoint.Object); err != nil {
						return nil, err
					}
				}
				if edit.Original != nil {
					if e := s.dataObject(id, db, table, edit.Original.Ref.Object); e != nil {
						return nil, e
					}
				}
			}
			plan, err := r.PreviewEdits(ctx, id, s.dataDatabase(db), table, captured)
			if err == nil {
				err = s.require(r.Capabilities.EditableTables, id)
			}
			if err == nil && plan == nil {
				err = contract.ErrUnsupported
			}
			var object contract.ObjectRef
			if err == nil {
				object = plan.Snapshot().Object
				if object.ProfileID != id {
					err = connections.ErrInvalid
				} else {
					err = s.dataObject(id, db, table, object)
				}
			}
			if err == nil {
				err = s.require(r.Capabilities.EditableTables, id)
			}
			if err != nil {
				if plan != nil {
					_ = plan.Close()
				}
				return nil, err
			}
			return &dataMutationPlan{session: s, object: object, raw: plan}, nil
		}
	}
	if r.ReadGraphEndpoints != nil {
		out.ReadGraphEndpoints = func(ctx context.Context, id int64, db, table, source, target string) (*contract.DataGraphEndpoints, error) {
			if err := s.require(r.Capabilities.EditableTables, id); err != nil {
				return nil, err
			}
			endpoints, err := r.ReadGraphEndpoints(ctx, id, s.dataDatabase(db), table, source, target)
			if err != nil {
				return nil, err
			}
			if err := s.require(r.Capabilities.EditableTables, id); err != nil {
				return nil, err
			}
			if endpoints == nil || endpoints.Object.ProfileID != id || endpoints.Object.Kind != "relationship" || endpoints.Source.ElementID != source || endpoints.Target.ElementID != target {
				return nil, connections.ErrInvalid
			}
			if err := s.dataObject(id, db, table, endpoints.Object); err != nil {
				return nil, err
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := s.require(r.Capabilities.EditableTables, id); err != nil {
				return nil, err
			}
			return contract.CloneDataGraphEndpoints(endpoints), nil
		}
	}
	out = mSessionDataKeyPrefixDelete(s, r, out)
	out = mSessionDataKeyPrefixDeleteSet(s, r, out)
	if r.PreviewKeyCopy != nil {
		out.PreviewKeyCopy = func(ctx context.Context, id int64, db, table string, request contract.DataKeyCopy) (contract.DataMutationPlan, error) {
			if err := s.require(r.Capabilities.EditableTables && r.Capabilities.KeyValues, id); err != nil {
				return nil, err
			}
			captured := contract.CloneDataKeyCopy(request)
			if captured.Source == nil || captured.Source.Ref.Object.ProfileID != id {
				return nil, connections.ErrInvalid
			}
			object := captured.Source.Ref.Object
			if err := s.dataObject(id, db, table, object); err != nil {
				return nil, err
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			plan, err := r.PreviewKeyCopy(ctx, id, s.dataDatabase(db), table, captured)
			if err == nil {
				err = s.require(r.Capabilities.EditableTables && r.Capabilities.KeyValues, id)
			}
			if err == nil && plan == nil {
				err = contract.ErrUnsupported
			}
			if err == nil && plan.Snapshot().Object != object {
				err = connections.ErrInvalid
			}
			if err == nil {
				err = ctx.Err()
			}
			if err == nil {
				err = s.require(r.Capabilities.EditableTables && r.Capabilities.KeyValues, id)
			}
			if err != nil {
				if plan != nil {
					_ = plan.Close()
				}
				return nil, err
			}
			return &dataMutationPlan{session: s, object: object, raw: plan}, nil
		}
	}
	if r.SubmitEdits != nil {
		out.SubmitEdits = func(ctx context.Context, id int64, db, table string, plan contract.DataMutationPlan) (*contract.DataEditResult, error) {
			if e := s.require(r.Capabilities.EditableTables, id); e != nil {
				return nil, e
			}
			bound, ok := plan.(*dataMutationPlan)
			if !ok || bound == nil || bound.session != s {
				return nil, connections.ErrInvalid
			}
			if err := s.dataObject(id, db, table, bound.object); err != nil {
				return nil, err
			}
			return r.SubmitEdits(ctx, id, s.dataDatabase(db), table, bound.raw)
		}
	}
	if r.RowReader != nil {
		out.RowReader = func(ctx context.Context, id int64, db, table string, ref contract.RowRef) (*contract.DataRow, error) {
			if e := s.require(true, id); e != nil {
				return nil, e
			}
			if e := s.dataObject(id, db, table, ref.Object); e != nil {
				return nil, e
			}
			return r.RowReader(ctx, id, s.dataDatabase(db), table, ref)
		}
	}
	if r.Verify != nil {
		out.Verify = func(ctx context.Context, id int64, db, table string, result *contract.DataEditResult) (*contract.DataVerification, error) {
			if e := s.require(true, id); e != nil {
				return nil, e
			}
			return r.Verify(ctx, id, s.dataDatabase(db), table, result)
		}
	}
	if r.ExportStream != nil {
		out.ExportStream = func(ctx context.Context, request contract.DataExportRequest, sink func(contract.DataExportRecord) error) error {
			o := request.Object
			if e := s.require(r.Capabilities.Export, o.ProfileID); e != nil {
				return e
			}
			if ctx == nil || sink == nil {
				return connections.ErrInvalid
			}
			if e := s.dataObject(o.ProfileID, o.Catalog, o.Name, o); e != nil {
				return e
			}
			if request.Options.Object != (contract.ObjectRef{}) && request.Options.Object != o {
				return connections.ErrInvalid
			}
			if request.Rows != nil && len(request.Rows) == 0 {
				return connections.ErrInvalid
			}
			for _, row := range request.Rows {
				if row == nil || row.Ref.Object != o {
					return connections.ErrInvalid
				}
			}
			captured := request.Clone()
			err := r.ExportStream(ctx, captured, func(record contract.DataExportRecord) error {
				if e := s.require(r.Capabilities.Export, o.ProfileID); e != nil {
					return e
				}
				if e := ctx.Err(); e != nil {
					return e
				}
				return sink(record)
			})
			return errors.Join(err, ctx.Err(), s.require(r.Capabilities.Export, o.ProfileID))
		}
	}
	if r.Exporter != nil {
		out.Exporter = func(ctx context.Context, id int64, db, table string, options contract.DataOptions, columns []string, sink func([]contract.DataValue) error) error {
			if e := s.require(r.Capabilities.Export, id); e != nil {
				return e
			}
			if e := s.dataObject(id, db, table, options.Object); e != nil {
				return e
			}
			return r.Exporter(ctx, id, s.dataDatabase(db), table, options, columns, sink)
		}
	}
	if r.Analyzer != nil {
		out.Analyzer = func(ctx context.Context, id int64, db, table string, options contract.DataOptions, columns []string) (*contract.DataAnalysis, error) {
			if e := s.require(r.Capabilities.Analysis, id); e != nil {
				return nil, e
			}
			if e := s.dataObject(id, db, table, options.Object); e != nil {
				return nil, e
			}
			return r.Analyzer(ctx, id, s.dataDatabase(db), table, options, columns)
		}
	}
	if r.NewTableImporter != nil {
		out.NewTableImporter = func(ctx context.Context, id int64, db, table string, columns []contract.DataImportColumn, edits []contract.DataEdit) (*contract.DataNewTableImportResult, error) {
			if e := s.require(r.Capabilities.Import, id); e != nil {
				return nil, e
			}
			return r.NewTableImporter(ctx, id, s.dataDatabase(db), table, columns, edits)
		}
	}
	if r.Importer != nil {
		out.Importer = func(ctx context.Context, id int64, db, table string, req contract.DataImportRequest) (*contract.DataImportResult, error) {
			if e := s.require(r.Capabilities.Import, id); e != nil {
				return nil, e
			}
			result, err := r.Importer(ctx, id, s.dataDatabase(db), table, req)
			if result != nil && len(result.Receipts) > 0 {
				copy := *result
				copy.Receipts = slices.Clone(result.Receipts)
				for i, receipt := range copy.Receipts {
					translated, e := s.importReceipt(id, db, table, receipt)
					copy.Receipts[i] = translated
					err = errors.Join(err, e)
				}
				result = &copy
			}
			return result, err
		}
	}
	if r.StreamImporter != nil {
		out.StreamImporter = func(ctx context.Context, id int64, db, table string, req contract.DataImportStreamRequest) (*contract.DataImportStreamResult, error) {
			if e := s.require(r.Capabilities.Import, id); e != nil {
				return nil, e
			}
			if req.Generation != 0 && req.Generation != s.generation {
				return nil, contract.ErrRevoked
			}
			req.Generation = s.raw.Generation()
			if record := req.RecordReceipt; record != nil {
				req.RecordReceipt = func(receipt contract.DataImportBatchReceipt) error {
					translated, err := s.importReceipt(id, db, table, receipt)
					if err != nil {
						return err
					}
					return record(translated)
				}
			}
			result, err := r.StreamImporter(ctx, id, s.dataDatabase(db), table, req)
			if result != nil && result.LastReceipt != nil {
				copy := *result
				translated, e := s.importReceipt(id, db, table, *result.LastReceipt)
				copy.LastReceipt = &translated
				result, err = &copy, errors.Join(err, e)
			}
			return result, err
		}
	}
	if r.TableMetadata != nil {
		out.TableMetadata = func(ctx context.Context, id int64, db, table string) (*contract.TableStructure, error) {
			if e := s.require(r.Capabilities.Metadata, id); e != nil {
				return nil, e
			}
			nativeDB := s.dataDatabase(db)
			value, err := r.TableMetadata(ctx, id, nativeDB, table)
			if value != nil && s.kind == connections.Solr && value.Database == nativeDB && value.Name == table {
				copy := *value
				copy.Database = db
				value = &copy
			}
			return value, err
		}
	}
	if r.TableInfo != nil {
		out.TableInfo = func(ctx context.Context, id int64, db, table string) (*contract.TableInfo, error) {
			if e := s.require(r.Capabilities.Metadata, id); e != nil {
				return nil, e
			}
			nativeDB := s.dataDatabase(db)
			value, err := r.TableInfo(ctx, id, nativeDB, table)
			if value != nil && s.kind == connections.Solr && value.Database == nativeDB && value.Name == table {
				copy := *value
				copy.Database = db
				value = &copy
			}
			return value, err
		}
	}
	if r.Count != nil {
		out.Count = func(ctx context.Context, id int64, db, table string) (int64, error) {
			if e := s.require(r.Capabilities.Count, id); e != nil {
				return 0, e
			}
			return r.Count(ctx, id, s.dataDatabase(db), table)
		}
	}
	if r.FilteredCount != nil {
		out.FilteredCount = func(ctx context.Context, id int64, db, table string, request contract.DataCountRequest) (*contract.DataFilteredCount, error) {
			if e := s.require(r.Capabilities.Count, id); e != nil {
				return nil, e
			}
			if request.Object.ProfileID != id {
				return nil, connections.ErrInvalid
			}
			if e := s.dataObject(id, db, table, request.Object); e != nil {
				return nil, e
			}
			captured := request.Clone()
			value, err := r.FilteredCount(ctx, id, s.dataDatabase(db), table, captured.Clone())
			if err != nil {
				return nil, err
			}
			if err := s.require(r.Capabilities.Count, id); err != nil {
				return nil, err
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if value == nil || value.Count.Value < 0 || !reflect.DeepEqual(value.Request, captured) {
				return nil, connections.ErrInvalid
			}
			copy := *value
			copy.Request = value.Request.Clone()
			return &copy, nil
		}
	}
	if r.CountObservation != nil {
		out.CountObservation = func(ctx context.Context, id int64, db, table string) (*contract.DataCount, error) {
			if e := s.require(r.Capabilities.Count, id); e != nil {
				return nil, e
			}
			return r.CountObservation(ctx, id, s.dataDatabase(db), table)
		}
	}
	if r.Chunk != nil {
		out.Chunk = func(ctx context.Context, id int64, db, table, column string, ref contract.RowRef, offset int64, units int) (*contract.FieldChunk, error) {
			if e := s.require(r.Capabilities.FieldChunks, id); e != nil {
				return nil, e
			}
			if e := s.dataObject(id, db, table, ref.Object); e != nil {
				return nil, e
			}
			return r.Chunk(ctx, id, s.dataDatabase(db), table, column, ref, offset, units)
		}
	}
	if r.JSONL != nil {
		out.JSONL = func(ctx context.Context, object contract.ObjectRef, w io.Writer) error {
			if e := s.require(r.Capabilities.JSONL, object.ProfileID); e != nil {
				return e
			}
			return r.JSONL(ctx, object, w)
		}
	}
	return out
}

// Only the runtime boundary translates provider generations. Original native
// response bytes and inclusive source row ranges remain untouched.
func (s *session) importReceipt(id int64, db, table string, receipt contract.DataImportBatchReceipt) (contract.DataImportBatchReceipt, error) {
	if err := contract.ValidateDataImportBatchReceipt(receipt); err != nil {
		return receipt, err
	}
	if receipt.Object.ProfileID != id || receipt.Object.Kind != "table" {
		return receipt, connections.ErrInvalid
	}
	if receipt.Generation != s.raw.Generation() {
		return receipt, contract.ErrRevoked
	}
	if err := s.dataObject(id, db, table, receipt.Object); err != nil {
		return receipt, err
	}
	receipt.Generation = s.generation
	return contract.CloneDataImportBatchReceipt(receipt), nil
}

type dataDocumentLease struct {
	session *session
	raw     contract.DataDocumentLease
}

type dataMutationPlan struct {
	session *session
	object  contract.ObjectRef
	raw     contract.DataMutationPlan
}

func (p *dataMutationPlan) Snapshot() contract.DataMutationSnapshot {
	return contract.CloneDataMutationSnapshot(p.raw.Snapshot())
}
func (p *dataMutationPlan) Close() error { return p.raw.Close() }

// Workbench labels resolve through the owning session. Solr's native data
// leases retain the observed endpoint catalog as their immutable identity.
func (s *session) dataDatabase(label string) string {
	if s.kind == connections.Solr {
		return s.Namespace(label).Catalog
	}
	return label
}

func (l *dataDocumentLease) Runtime() contract.DataRuntime {
	r := l.raw.Runtime()
	r.ReserveDocument = nil
	r.Capabilities = contract.IntersectCapabilities(r.Capabilities, l.session.Capabilities())
	r.Capabilities = contract.BoundDataCapabilities(r)
	return mSessionData(l.session, r)
}
func (l *dataDocumentLease) Close() error { return l.raw.Close() }

func cloneColumns(v []string) []string {
	if v == nil {
		return nil
	}
	return append([]string{}, v...)
}

func (s *session) dataObject(id int64, db, table string, o contract.ObjectRef) error {
	if o.ProfileID == 0 {
		return nil
	}
	if o.ProfileID != id || o.Name != table || o.Namespace() != s.Namespace(db) {
		return connections.ErrInvalid
	}
	return nil
}
