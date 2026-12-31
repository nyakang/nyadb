package connectioneditor

import "github.com/nyakang/nyadb/internal/services/connections"

// selectRESTTLSFile applies a native certificate picker result to REST and
// gRPC clients that support the same CA/mTLS file trio. It returns true for
// recognized picker kinds, including rejected completions, so callers do not
// fall through to another engine's file handling.
func (s *State) selectRESTTLSFile(kind EngineFile, path string) bool {
	if path == "" {
		return false
	}
	var profileKind connections.Kind
	var slot *string
	switch kind {
	case MeilisearchCAFile, MeilisearchCertificateFile, MeilisearchKeyFile:
		profileKind = connections.Meilisearch
		switch kind {
		case MeilisearchCAFile:
			slot = &s.connectionDraft.MeilisearchOptions.CAFile
		case MeilisearchCertificateFile:
			slot = &s.connectionDraft.MeilisearchOptions.ClientCertFile
		case MeilisearchKeyFile:
			slot = &s.connectionDraft.MeilisearchOptions.ClientKeyFile
		}
	case QdrantCAFile, QdrantCertificateFile, QdrantKeyFile:
		profileKind = connections.Qdrant
		switch kind {
		case QdrantCAFile:
			slot = &s.connectionDraft.QdrantOptions.CAFile
		case QdrantCertificateFile:
			slot = &s.connectionDraft.QdrantOptions.ClientCertFile
		case QdrantKeyFile:
			slot = &s.connectionDraft.QdrantOptions.ClientKeyFile
		}
	case WeaviateCAFile, WeaviateCertificateFile, WeaviateKeyFile:
		profileKind = connections.Weaviate
		switch kind {
		case WeaviateCAFile:
			slot = &s.connectionDraft.WeaviateOptions.CAFile
		case WeaviateCertificateFile:
			slot = &s.connectionDraft.WeaviateOptions.ClientCertFile
		case WeaviateKeyFile:
			slot = &s.connectionDraft.WeaviateOptions.ClientKeyFile
		}
	case MilvusCAFile, MilvusCertificateFile, MilvusKeyFile:
		profileKind = connections.Milvus
		switch kind {
		case MilvusCAFile:
			slot = &s.connectionDraft.MilvusOptions.CAFile
		case MilvusCertificateFile:
			slot = &s.connectionDraft.MilvusOptions.ClientCertFile
		case MilvusKeyFile:
			slot = &s.connectionDraft.MilvusOptions.ClientKeyFile
		}
	case ChromaCAFile, ChromaCertificateFile, ChromaKeyFile:
		profileKind = connections.ChromaDB
		switch kind {
		case ChromaCAFile:
			slot = &s.connectionDraft.ChromaOptions.CAFile
		case ChromaCertificateFile:
			slot = &s.connectionDraft.ChromaOptions.ClientCertFile
		case ChromaKeyFile:
			slot = &s.connectionDraft.ChromaOptions.ClientKeyFile
		}
	default:
		return false
	}
	if s.connectionDraft.Kind != profileKind || s.connectionDraft.TLSMode == "disable" || slot == nil {
		return true
	}
	s.cancelMySQLConnectionTest()
	*slot = path
	s.connectionError = ""
	return true
}

func (s *State) selectAnalyticalCAFile(kind EngineFile, path string) bool {
	if path == "" {
		return false
	}
	var expected connections.Kind
	var slot *string
	switch kind {
	case StarRocksCAFile:
		expected, slot = connections.StarRocks, &s.connectionDraft.StarRocksOptions.CAFile
	case DorisCAFile:
		expected, slot = connections.Doris, &s.connectionDraft.DorisOptions.CAFile
	case SelectDBCAFile:
		expected, slot = connections.SelectDB, &s.connectionDraft.SelectDBOptions.CAFile
	default:
		return false
	}
	if s.connectionDraft.Kind != expected || s.connectionDraft.TLSMode == "disable" {
		return true
	}
	s.cancelMySQLConnectionTest()
	*slot = path
	s.connectionError = ""
	return true
}

func (s *State) selectHBaseTDengineTLSFile(kind EngineFile, path string) bool {
	if path == "" {
		return false
	}
	if kind >= HBaseCAFile && kind <= HBaseKeyFile {
		if s.connectionDraft.Kind != connections.HBase || s.connectionDraft.TLSMode == "disable" {
			return true
		}
		s.cancelMySQLConnectionTest()
		switch kind {
		case HBaseCAFile:
			s.hbaseCAFile = path
		case HBaseCertificateFile:
			s.hbaseClientCertFile = path
		case HBaseKeyFile:
			s.hbaseClientKeyFile = path
		}
		s.connectionError = ""
		return true
	}
	if kind == TDengineCAFile {
		if s.connectionDraft.Kind != connections.TDengine || s.connectionDraft.TLSMode == "disable" {
			return true
		}
		s.cancelMySQLConnectionTest()
		s.connectionDraft.TDengineOptions.CAFile = path
		s.connectionError = ""
		return true
	}
	return false
}

func (s *State) selectCAOnlyTLSFile(kind EngineFile, path string) bool {
	if path == "" {
		return false
	}
	var expected connections.Kind
	var slot *string
	switch kind {
	case GBase8cCAFile, HighGoCAFile, VastbaseCAFile:
		if !s.connectionDraft.Kind.SupportsSchemaAgentTLS() || !schemaAgentVerifiesServer(s.connectionDraft.TLSMode) {
			return true
		}
		_, picker := schemaAgentTLSProduct(s.connectionDraft.Kind)
		if picker != kind {
			return true
		}
		expected, slot = s.connectionDraft.Kind, &s.connectionDraft.SchemaAgentOptions.CAFile
	case VastbaseCertificateFile:
		expected, slot = connections.Vastbase, &s.connectionDraft.SchemaAgentOptions.ClientCertFile
	case VastbaseKeyFile:
		expected, slot = connections.Vastbase, &s.connectionDraft.SchemaAgentOptions.ClientKeyFile
	case DB2ServerCertificateFile:
		if s.connectionDraft.TLSMode != "verify-ca" && s.connectionDraft.TLSMode != "verify-full" {
			return true
		}
		expected, slot = connections.DB2, &s.connectionDraft.DB2Options.CertificateFile
	case ElasticsearchCAFile:
		expected, slot = connections.Elasticsearch, &s.connectionDraft.ElasticsearchOptions.CAFile
	case EasysearchCAFile:
		expected, slot = connections.Easysearch, &s.connectionDraft.EasysearchOptions.CAFile
	case SolrCAFile:
		expected, slot = connections.Solr, &s.connectionDraft.SolrOptions.CAFile
	case CouchDBCAFile:
		expected, slot = connections.CouchDB, &s.connectionDraft.CouchDBOptions.CAFile
	case InfluxDBCAFile:
		expected, slot = connections.InfluxDB, &s.connectionDraft.InfluxDBOptions.CAFile
	case InfluxDB3CAFile:
		expected, slot = connections.InfluxDB3, &s.connectionDraft.InfluxDB3Options.CAFile
	case VictoriaMetricsCAFile:
		expected, slot = connections.VictoriaMetrics, &s.connectionDraft.VictoriaMetricsOptions.CAFile
	case CassandraCAFile:
		expected, slot = connections.Cassandra, &s.connectionDraft.CassandraOptions.CAFile
	case SQLServerCAFile:
		expected, slot = connections.SQLServer, &s.connectionDraft.SQLServerOptions.CAFile
	case MongoDBCAFile:
		expected, slot = connections.MongoDB, &s.connectionDraft.MongoDBOptions.CAFile
	case RedisCAFile:
		expected, slot = connections.Redis, &s.connectionDraft.RedisOptions.CAFile
	case RedisSentinelCAFile:
		expected, slot = connections.Redis, &s.connectionDraft.RedisOptions.SentinelCAFile
	case QuestDBCAFile:
		expected, slot = connections.QuestDB, &s.connectionDraft.QuestDBOptions.CAFile
	case OracleCAFile:
		expected, slot = connections.Oracle, &s.connectionDraft.OracleOptions.CAFile
	case DynamoDBCAFile:
		expected, slot = connections.DynamoDB, &s.connectionDraft.DynamoDBOptions.CAFile
	default:
		return false
	}
	if s.connectionDraft.Kind != expected || s.connectionDraft.TLSMode == "disable" {
		return true
	}
	s.cancelMySQLConnectionTest()
	*slot = path
	s.connectionError = ""
	return true
}
