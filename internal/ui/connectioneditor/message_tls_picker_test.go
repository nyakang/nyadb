package connectioneditor

import (
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestMessageEditorsTLSFilePickersRejectStaleAndDisabledCompletions(t *testing.T) {
	tests := []struct {
		name          string
		kind          connections.Kind
		ca, cert, key EngineFile
		get           func(*connections.Profile) (string, string, string)
	}{
		{"RabbitMQ", connections.RabbitMQ, RabbitMQCAFile, RabbitMQCertificateFile, RabbitMQKeyFile, func(p *connections.Profile) (string, string, string) {
			return p.RabbitMQOptions.CAFile, p.RabbitMQOptions.ClientCertFile, p.RabbitMQOptions.ClientKeyFile
		}},
		{"Kafka", connections.Kafka, KafkaCAFile, KafkaCertificateFile, KafkaKeyFile, func(p *connections.Profile) (string, string, string) {
			return p.KafkaOptions.CAFile, p.KafkaOptions.ClientCertFile, p.KafkaOptions.ClientKeyFile
		}},
		{"Pulsar", connections.Pulsar, PulsarCAFile, PulsarCertificateFile, PulsarKeyFile, func(p *connections.Profile) (string, string, string) {
			return p.PulsarOptions.CAFile, p.PulsarOptions.ClientCertFile, p.PulsarOptions.ClientKeyFile
		}},
		{"MQTT", connections.MQTT, MQTTCAFile, MQTTCertificateFile, MQTTKeyFile, func(p *connections.Profile) (string, string, string) {
			return p.MQTTOptions.CAFile, p.MQTTOptions.ClientCertFile, p.MQTTOptions.ClientKeyFile
		}},
		{"Meilisearch", connections.Meilisearch, MeilisearchCAFile, MeilisearchCertificateFile, MeilisearchKeyFile, func(p *connections.Profile) (string, string, string) {
			return p.MeilisearchOptions.CAFile, p.MeilisearchOptions.ClientCertFile, p.MeilisearchOptions.ClientKeyFile
		}},
		{"Qdrant", connections.Qdrant, QdrantCAFile, QdrantCertificateFile, QdrantKeyFile, func(p *connections.Profile) (string, string, string) {
			return p.QdrantOptions.CAFile, p.QdrantOptions.ClientCertFile, p.QdrantOptions.ClientKeyFile
		}},
		{"Weaviate", connections.Weaviate, WeaviateCAFile, WeaviateCertificateFile, WeaviateKeyFile, func(p *connections.Profile) (string, string, string) {
			return p.WeaviateOptions.CAFile, p.WeaviateOptions.ClientCertFile, p.WeaviateOptions.ClientKeyFile
		}},
		{"Milvus", connections.Milvus, MilvusCAFile, MilvusCertificateFile, MilvusKeyFile, func(p *connections.Profile) (string, string, string) {
			return p.MilvusOptions.CAFile, p.MilvusOptions.ClientCertFile, p.MilvusOptions.ClientKeyFile
		}},
		{"ChromaDB", connections.ChromaDB, ChromaCAFile, ChromaCertificateFile, ChromaKeyFile, func(p *connections.Profile) (string, string, string) {
			return p.ChromaOptions.CAFile, p.ChromaOptions.ClientCertFile, p.ChromaOptions.ClientKeyFile
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, _ := profileTestState(t)
			if err := s.OpenNew(tc.kind, ""); err != nil {
				t.Fatal(err)
			}
			s.connectionDraft.TLSMode = "verify-full"
			s.SetEngineFilePicker(func(EngineFile, int, uint64) {})
			version := s.EngineFileVersion()
			s.SelectEngineFile(tc.ca, -1, version, "/owned/ca.pem")
			s.SelectEngineFile(tc.cert, -1, version, "/owned/client.crt")
			s.SelectEngineFile(tc.key, -1, version, "/owned/client.key")
			ca, cert, key := tc.get(&s.connectionDraft)
			if ca != "/owned/ca.pem" || cert != "/owned/client.crt" || key != "/owned/client.key" {
				t.Fatalf("fresh TLS picker selection lost: %q %q %q", ca, cert, key)
			}
			s.SelectEngineFile(tc.ca, -1, version-1, "/late/ca.pem")
			if ca, _, _ := tc.get(&s.connectionDraft); ca != "/owned/ca.pem" {
				t.Fatal("stale TLS picker completion was accepted")
			}
			s.connectionDraft.TLSMode = "disable"
			s.SelectEngineFile(tc.ca, -1, s.EngineFileVersion(), "/disabled/ca.pem")
			if ca, _, _ := tc.get(&s.connectionDraft); ca != "/owned/ca.pem" {
				t.Fatal("disabled TLS picker completion was accepted")
			}
		})
	}
}

func TestAnalyticalEditorsCAPickersRejectStaleAndDisabledCompletions(t *testing.T) {
	tests := []struct {
		name string
		kind connections.Kind
		file EngineFile
		get  func(*connections.Profile) string
	}{
		{"StarRocks", connections.StarRocks, StarRocksCAFile, func(p *connections.Profile) string { return p.StarRocksOptions.CAFile }},
		{"Doris", connections.Doris, DorisCAFile, func(p *connections.Profile) string { return p.DorisOptions.CAFile }},
		{"SelectDB", connections.SelectDB, SelectDBCAFile, func(p *connections.Profile) string { return p.SelectDBOptions.CAFile }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, _ := profileTestState(t)
			if err := s.OpenNew(tc.kind, ""); err != nil {
				t.Fatal(err)
			}
			s.connectionDraft.TLSMode = "verify-full"
			version := s.EngineFileVersion()
			s.SelectEngineFile(tc.file, -1, version, "/owned/ca.pem")
			if got := tc.get(&s.connectionDraft); got != "/owned/ca.pem" {
				t.Fatalf("fresh CA picker selection lost: %q", got)
			}
			s.SelectEngineFile(tc.file, -1, version-1, "/late/ca.pem")
			if got := tc.get(&s.connectionDraft); got != "/owned/ca.pem" {
				t.Fatal("stale CA picker completion was accepted")
			}
			s.connectionDraft.TLSMode = "disable"
			s.SelectEngineFile(tc.file, -1, s.EngineFileVersion(), "/disabled/ca.pem")
			if got := tc.get(&s.connectionDraft); got != "/owned/ca.pem" {
				t.Fatal("disabled CA picker completion was accepted")
			}
		})
	}
}

func TestHBaseAndTDengineTLSFilePickersRejectStaleAndDisabledCompletions(t *testing.T) {
	t.Run("HBase", func(t *testing.T) {
		s, _, _, _ := profileTestState(t)
		if err := s.OpenNew(connections.HBase, ""); err != nil {
			t.Fatal(err)
		}
		s.connectionDraft.TLSMode = "verify-full"
		version := s.EngineFileVersion()
		s.SelectEngineFile(HBaseCAFile, -1, version, "/owned/ca.pem")
		s.SelectEngineFile(HBaseCertificateFile, -1, version, "/owned/client.crt")
		s.SelectEngineFile(HBaseKeyFile, -1, version, "/owned/client.key")
		if s.hbaseCAFile != "/owned/ca.pem" || s.hbaseClientCertFile != "/owned/client.crt" || s.hbaseClientKeyFile != "/owned/client.key" {
			t.Fatal("fresh HBase TLS picker selection lost")
		}
		s.SelectEngineFile(HBaseCAFile, -1, version-1, "/late/ca.pem")
		if s.hbaseCAFile != "/owned/ca.pem" {
			t.Fatal("stale HBase TLS picker completion was accepted")
		}
		s.connectionDraft.TLSMode = "disable"
		s.SelectEngineFile(HBaseCAFile, -1, s.EngineFileVersion(), "/disabled/ca.pem")
		if s.hbaseCAFile != "/owned/ca.pem" {
			t.Fatal("disabled HBase TLS picker completion was accepted")
		}
	})
	t.Run("TDengine", func(t *testing.T) {
		s, _, _, _ := profileTestState(t)
		if err := s.OpenNew(connections.TDengine, ""); err != nil {
			t.Fatal(err)
		}
		s.connectionDraft.TLSMode = "verify-full"
		version := s.EngineFileVersion()
		s.SelectEngineFile(TDengineCAFile, -1, version, "/owned/ca.pem")
		if s.connectionDraft.TDengineOptions.CAFile != "/owned/ca.pem" {
			t.Fatal("fresh TDengine CA picker selection lost")
		}
		s.SelectEngineFile(TDengineCAFile, -1, version-1, "/late/ca.pem")
		if s.connectionDraft.TDengineOptions.CAFile != "/owned/ca.pem" {
			t.Fatal("stale TDengine CA picker completion was accepted")
		}
		s.connectionDraft.TLSMode = "disable"
		s.SelectEngineFile(TDengineCAFile, -1, s.EngineFileVersion(), "/disabled/ca.pem")
		if s.connectionDraft.TDengineOptions.CAFile != "/owned/ca.pem" {
			t.Fatal("disabled TDengine CA picker completion was accepted")
		}
	})
}

func TestCAOnlyEditorsPickersRejectStaleAndDisabledCompletions(t *testing.T) {
	tests := []struct {
		name string
		kind connections.Kind
		file EngineFile
		get  func(*connections.Profile) string
	}{
		{"Elasticsearch", connections.Elasticsearch, ElasticsearchCAFile, func(p *connections.Profile) string { return p.ElasticsearchOptions.CAFile }},
		{"Easysearch", connections.Easysearch, EasysearchCAFile, func(p *connections.Profile) string { return p.EasysearchOptions.CAFile }},
		{"Solr", connections.Solr, SolrCAFile, func(p *connections.Profile) string { return p.SolrOptions.CAFile }},
		{"CouchDB", connections.CouchDB, CouchDBCAFile, func(p *connections.Profile) string { return p.CouchDBOptions.CAFile }},
		{"InfluxDB", connections.InfluxDB, InfluxDBCAFile, func(p *connections.Profile) string { return p.InfluxDBOptions.CAFile }},
		{"InfluxDB3", connections.InfluxDB3, InfluxDB3CAFile, func(p *connections.Profile) string { return p.InfluxDB3Options.CAFile }},
		{"VictoriaMetrics", connections.VictoriaMetrics, VictoriaMetricsCAFile, func(p *connections.Profile) string { return p.VictoriaMetricsOptions.CAFile }},
		{"Cassandra", connections.Cassandra, CassandraCAFile, func(p *connections.Profile) string { return p.CassandraOptions.CAFile }},
		{"SQLServer", connections.SQLServer, SQLServerCAFile, func(p *connections.Profile) string { return p.SQLServerOptions.CAFile }},
		{"MongoDB", connections.MongoDB, MongoDBCAFile, func(p *connections.Profile) string { return p.MongoDBOptions.CAFile }},
		{"Redis", connections.Redis, RedisCAFile, func(p *connections.Profile) string { return p.RedisOptions.CAFile }},
		{"RedisSentinel", connections.Redis, RedisSentinelCAFile, func(p *connections.Profile) string { return p.RedisOptions.SentinelCAFile }},
		{"QuestDB", connections.QuestDB, QuestDBCAFile, func(p *connections.Profile) string { return p.QuestDBOptions.CAFile }},
		{"Oracle", connections.Oracle, OracleCAFile, func(p *connections.Profile) string { return p.OracleOptions.CAFile }},
		{"DynamoDB", connections.DynamoDB, DynamoDBCAFile, func(p *connections.Profile) string { return p.DynamoDBOptions.CAFile }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, _ := profileTestState(t)
			if err := s.OpenNew(tc.kind, ""); err != nil {
				t.Fatal(err)
			}
			s.connectionDraft.TLSMode = "verify-full"
			version := s.EngineFileVersion()
			s.SelectEngineFile(tc.file, -1, version, "/owned/ca.pem")
			if got := tc.get(&s.connectionDraft); got != "/owned/ca.pem" {
				t.Fatalf("fresh CA picker selection lost: %q", got)
			}
			s.SelectEngineFile(tc.file, -1, version-1, "/late/ca.pem")
			if got := tc.get(&s.connectionDraft); got != "/owned/ca.pem" {
				t.Fatal("stale CA picker completion was accepted")
			}
			s.connectionDraft.TLSMode = "disable"
			s.SelectEngineFile(tc.file, -1, s.EngineFileVersion(), "/disabled/ca.pem")
			if got := tc.get(&s.connectionDraft); got != "/owned/ca.pem" {
				t.Fatal("disabled CA picker completion was accepted")
			}
		})
	}
}
