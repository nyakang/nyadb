package localdb

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/nyakang/nyadb/internal/services/connections"
)

// Keep the existing column and MySQL JSON format. Other engines use an
// explicit versioned envelope; older empty records receive engine defaults.
type engineOptionsEnvelope struct {
	InfluxDB        *connections.InfluxDBOptions        `json:"influxdb,omitempty"`
	InfluxDB3       *connections.InfluxDB3Options       `json:"influxdb3,omitempty"`
	VictoriaMetrics *connections.VictoriaMetricsOptions `json:"victoriametrics,omitempty"`
	Milvus          *connections.MilvusOptions          `json:"milvus,omitempty"`
	Weaviate        *connections.WeaviateOptions        `json:"weaviate,omitempty"`
	Chroma          *connections.ChromaOptions          `json:"chromadb,omitempty"`
	Manticore       *connections.ManticoreOptions       `json:"manticoresearch,omitempty"`
	PrestoSQL       *connections.PrestoSQLOptions       `json:"prestosql,omitempty"`
	Access          *connections.AccessOptions          `json:"access,omitempty"`
	DB2             *connections.DB2Options             `json:"db2,omitempty"`
	Phoenix         *connections.PhoenixOptions         `json:"phoenix,omitempty"`
	Dremio          *connections.DremioOptions          `json:"dremio,omitempty"`
	Xugu            *connections.SchemaAgentOptions     `json:"xugu,omitempty"`
	Vastbase        *connections.SchemaAgentOptions     `json:"vastbase,omitempty"`
	Cache           *connections.SchemaAgentOptions     `json:"cache,omitempty"`
	UXDB            *connections.SchemaAgentOptions     `json:"uxdb,omitempty"`
	Vertica         *connections.SchemaAgentOptions     `json:"vertica,omitempty"`
	HighGo          *connections.SchemaAgentOptions     `json:"highgo,omitempty"`
	GBase8a         *connections.SchemaAgentOptions     `json:"gbase8a,omitempty"`
	GBase8s         *connections.SchemaAgentOptions     `json:"gbase8s,omitempty"`
	GBase8c         *connections.SchemaAgentOptions     `json:"gbase8c,omitempty"`
	Oscar           *connections.SchemaAgentOptions     `json:"oscar,omitempty"`
	YashanDB        *connections.SchemaAgentOptions     `json:"yashandb,omitempty"`
	Kylin           *connections.KylinOptions           `json:"kylin,omitempty"`
	IRIS            *connections.IRISOptions            `json:"iris,omitempty"`
	Firebird        *connections.FirebirdOptions        `json:"firebird,omitempty"`
	Databend        *connections.DatabendOptions        `json:"databend,omitempty"`
	ZooKeeper       *connections.ZooKeeperOptions       `json:"zookeeper,omitempty"`
	TDengine        *connections.TDengineOptions        `json:"tdengine,omitempty"`
	IoTDB           *connections.IoTDBOptions           `json:"iotdb,omitempty"`
	HBase           *connections.HBaseOptions           `json:"hbase,omitempty"`
	ClickHouse      *connections.ClickHouseOptions      `json:"clickhouse,omitempty"`
	QuestDB         *connections.QuestDBOptions         `json:"questdb,omitempty"`
	RQLite          *connections.RQLiteOptions          `json:"rqlite,omitempty"`
	Turso           *connections.TursoOptions           `json:"turso,omitempty"`
	H2              *connections.H2Options              `json:"h2,omitempty"`
	SelectDB        *connections.SelectDBOptions        `json:"selectdb,omitempty"`
	Consul          *connections.ConsulOptions          `json:"consul,omitempty"`
	Etcd            *connections.EtcdOptions            `json:"etcd,omitempty"`
	Neo4j           *connections.Neo4jOptions           `json:"neo4j,omitempty"`
	Qdrant          *connections.QdrantOptions          `json:"qdrant,omitempty"`
	Meilisearch     *connections.MeilisearchOptions     `json:"meilisearch,omitempty"`
	CouchDB         *connections.CouchDBOptions         `json:"couchdb,omitempty"`
	Cassandra       *connections.CassandraOptions       `json:"cassandra,omitempty"`
	Solr            *connections.SolrOptions            `json:"solr,omitempty"`
	Easysearch      *connections.EasysearchOptions      `json:"easysearch,omitempty"`
	Elasticsearch   *connections.ElasticsearchOptions   `json:"elasticsearch,omitempty"`
	Trino           *connections.TrinoOptions           `json:"trino,omitempty"`
	StarRocks       *connections.StarRocksOptions       `json:"starrocks,omitempty"`
	Doris           *connections.DorisOptions           `json:"doris,omitempty"`
	Dameng          *connections.DamengOptions          `json:"dameng,omitempty"`
	GaussDB         *connections.GaussDBOptions         `json:"gaussdb,omitempty"`
	Redis           *connections.RedisOptions           `json:"redis,omitempty"`
	MongoDB         *connections.MongoDBOptions         `json:"mongodb,omitempty"`
	Oracle          *connections.OracleOptions          `json:"oracle,omitempty"`
	DuckDB          *connections.DuckDBOptions          `json:"duckdb,omitempty"`
	SQLServer       *connections.SQLServerOptions       `json:"sqlserver,omitempty"`
	DynamoDB        *connections.DynamoDBOptions        `json:"dynamodb,omitempty"`
	MQTT            *connections.MQTTOptions            `json:"mqtt,omitempty"`
	RabbitMQ        *connections.RabbitMQOptions        `json:"rabbitmq,omitempty"`
	Kafka           *connections.KafkaOptions           `json:"kafka,omitempty"`
	RocketMQ        *connections.RocketMQOptions        `json:"rocketmq,omitempty"`
	Pulsar          *connections.PulsarOptions          `json:"pulsar,omitempty"`
	Nacos           *connections.NacosOptions           `json:"nacos,omitempty"`
	Version         int                                 `json:"version"`
	Kind            connections.Kind                    `json:"kind"`
	PostgreSQL      *connections.PostgreSQLOptions      `json:"postgresql,omitempty"`
	SQLite          *connections.SQLiteOptions          `json:"sqlite,omitempty"`
}

func encodeProfileOptions(p connections.Profile) (string, error) {
	var value any
	switch p.Kind {
	case connections.NebulaGraph, connections.Ignite, connections.Ignite3, connections.Hive, connections.Spark, connections.Kyuubi, connections.Impala, connections.Exasol:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind}
	case connections.ManticoreSearch:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Manticore: &p.ManticoreOptions}
	case connections.PrestoSQL:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, PrestoSQL: &p.PrestoSQLOptions}
	case connections.Access:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Access: &p.AccessOptions}
	case connections.DB2:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, DB2: &p.DB2Options}
	case connections.Phoenix:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Phoenix: &p.PhoenixOptions}
	case connections.Dremio:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Dremio: &p.DremioOptions}
	case connections.Xugu:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Xugu: &p.SchemaAgentOptions}
	case connections.Vastbase:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Vastbase: &p.SchemaAgentOptions}
	case connections.Cache:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Cache: &p.SchemaAgentOptions}
	case connections.UXDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, UXDB: &p.SchemaAgentOptions}
	case connections.Vertica:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Vertica: &p.SchemaAgentOptions}
	case connections.HighGo:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, HighGo: &p.SchemaAgentOptions}
	case connections.GBase8a:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, GBase8a: &p.SchemaAgentOptions}
	case connections.GBase8s:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, GBase8s: &p.SchemaAgentOptions}
	case connections.GBase8c:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, GBase8c: &p.SchemaAgentOptions}
	case connections.Oscar:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Oscar: &p.SchemaAgentOptions}
	case connections.YashanDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, YashanDB: &p.SchemaAgentOptions}
	case connections.Kylin:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Kylin: &p.KylinOptions}
	case connections.IRIS:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, IRIS: &p.IRISOptions}
	case connections.Firebird:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Firebird: &p.FirebirdOptions}
	case connections.Databend:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Databend: &p.DatabendOptions}
	case connections.ZooKeeper:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, ZooKeeper: &p.ZooKeeperOptions}
	case connections.TDengine:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, TDengine: &p.TDengineOptions}
	case connections.IoTDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, IoTDB: &p.IoTDBOptions}
	case connections.HBase:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, HBase: &p.HBaseOptions}
	case connections.ClickHouse:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, ClickHouse: &p.ClickHouseOptions}
	case connections.QuestDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, QuestDB: &p.QuestDBOptions}
	case connections.RQLite:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, RQLite: &p.RQLiteOptions}
	case connections.Turso:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Turso: &p.TursoOptions}
	case connections.H2:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, H2: &p.H2Options}
	case connections.Consul:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Consul: &p.ConsulOptions}
	case connections.Etcd:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Etcd: &p.EtcdOptions}
	case connections.Neo4j:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Neo4j: &p.Neo4jOptions}
	case connections.VictoriaMetrics:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, VictoriaMetrics: &p.VictoriaMetricsOptions}
	case connections.InfluxDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, InfluxDB: &p.InfluxDBOptions}
	case connections.InfluxDB3:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, InfluxDB3: &p.InfluxDB3Options}
	case connections.Milvus:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Milvus: &p.MilvusOptions}
	case connections.Weaviate:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Weaviate: &p.WeaviateOptions}
	case connections.ChromaDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Chroma: &p.ChromaOptions}
	case connections.Qdrant:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Qdrant: &p.QdrantOptions}
	case connections.Meilisearch:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Meilisearch: &p.MeilisearchOptions}
	case connections.CouchDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, CouchDB: &p.CouchDBOptions}
	case connections.Cassandra:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Cassandra: &p.CassandraOptions}
	case connections.Solr:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Solr: &p.SolrOptions}
	case connections.Easysearch:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Easysearch: &p.EasysearchOptions}
	case connections.Elasticsearch:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Elasticsearch: &p.ElasticsearchOptions}
	case connections.Trino:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Trino: &p.TrinoOptions}
	case connections.StarRocks:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, StarRocks: &p.StarRocksOptions}
	case connections.Doris:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Doris: &p.DorisOptions}
	case connections.SelectDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, SelectDB: &p.SelectDBOptions}
	case connections.Dameng:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Dameng: &p.DamengOptions}
	case connections.GaussDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, GaussDB: &p.GaussDBOptions, PostgreSQL: &p.PostgreSQLOptions}
	case connections.Redis:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Redis: &p.RedisOptions}
	case connections.MongoDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, MongoDB: &p.MongoDBOptions}
	case connections.Oracle:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Oracle: &p.OracleOptions}
	case connections.DuckDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, DuckDB: &p.DuckDBOptions}
	case connections.SQLServer:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, SQLServer: &p.SQLServerOptions}
	case connections.DynamoDB:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, DynamoDB: &p.DynamoDBOptions}
	case connections.MQTT:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, MQTT: &p.MQTTOptions}
	case connections.RabbitMQ:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, RabbitMQ: &p.RabbitMQOptions}
	case connections.Kafka:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Kafka: &p.KafkaOptions}
	case connections.RocketMQ:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, RocketMQ: &p.RocketMQOptions}
	case connections.Pulsar:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Pulsar: &p.PulsarOptions}
	case connections.Nacos:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, Nacos: &p.NacosOptions}
	case connections.MySQL, connections.MariaDB, connections.TiDB, connections.OceanBase, connections.TDSQL, connections.PolarDB, connections.GreatSQL, connections.Dolt:
		value = p.MySQLAdvanced
	case connections.PostgreSQL, connections.Cloudberry, connections.OpenTenBase, connections.CockroachDB, connections.KWDB, connections.OpenGauss, connections.Kingbase:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, PostgreSQL: &p.PostgreSQLOptions}
	case connections.SQLite:
		value = engineOptionsEnvelope{Version: 1, Kind: p.Kind, SQLite: &p.SQLiteOptions}
	default:
		return "", connections.ErrInvalid
	}
	raw, err := json.Marshal(value)
	return string(raw), err
}
func decodeEngineOptions(p *connections.Profile, raw string) error {
	switch p.Kind {
	case connections.NebulaGraph, connections.Ignite, connections.Ignite3, connections.Hive, connections.Spark, connections.Kyuubi, connections.Impala, connections.Exasol, "nebula", "postgres":
		return decodeBasicOrAliasProfile(p, raw)
	}
	if p.Kind == connections.DynamoDB {
		return decodeDynamoDBSavedOptions(p, raw)
	}
	if p.Kind == connections.InfluxDB {
		return decodeInfluxDBSavedOptions(p, raw)
	}
	if p.Kind == connections.VictoriaMetrics {
		return decodeVictoriaMetricsSavedOptions(p, raw)
	}
	if p.Kind == connections.InfluxDB3 {
		return decodeInfluxDB3SavedOptions(p, raw)
	}
	if p.Kind == connections.Milvus {
		return decodeMilvusSavedOptions(p, raw)
	}
	if p.Kind == connections.Weaviate {
		return decodeWeaviateSavedOptions(p, raw)
	}
	if p.Kind == connections.ChromaDB {
		return decodeChromaSavedOptions(p, raw)
	}
	if p.Kind == connections.ManticoreSearch {
		return decodeManticoreSavedOptions(p, raw)
	}
	if p.Kind == connections.PrestoSQL {
		return decodePrestoSQLSavedOptions(p, raw)
	}
	if p.Kind == connections.Access {
		return decodeAccessSavedOptions(p, raw)
	}
	if p.Kind == connections.DB2 {
		return decodeDB2SavedOptions(p, raw)
	}
	switch p.Kind {
	case connections.Xugu, connections.YashanDB, connections.Oscar, connections.Vastbase, connections.GBase8a, connections.GBase8s, connections.GBase8c, connections.HighGo, connections.UXDB, connections.Cache, connections.Vertica, connections.Kylin, connections.Phoenix, connections.Dremio, connections.IRIS:
		return decodeManagedJDBCOptions(p, raw)
	}
	if p.Kind == connections.Firebird {
		return decodeFirebirdSavedOptions(p, raw)
	}
	if p.Kind == connections.Databend {
		return decodeDatabendSavedOptions(p, raw)
	}
	if p.Kind == connections.ZooKeeper {
		return decodeZooKeeperSavedOptions(p, raw)
	}
	if p.Kind == connections.TDengine {
		var envelope engineOptionsEnvelope
		var fields map[string]json.RawMessage
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if raw == "" || !uniqueNativeAuthOptionsJSON(raw) || decoder.Decode(&envelope) != nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || envelope.Version != 1 || envelope.Kind != p.Kind || envelope.TDengine == nil || fields["kind"] == nil || fields["version"] == nil || fields["tdengine"] == nil {
			return connections.ErrInvalid
		}
		p.TDengineOptions = *envelope.TDengine
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if p.Kind == connections.IoTDB {
		var envelope engineOptionsEnvelope
		var fields map[string]json.RawMessage
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if raw == "" || !uniqueNativeAuthOptionsJSON(raw) || decoder.Decode(&envelope) != nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || envelope.Version != 1 || envelope.Kind != p.Kind || envelope.IoTDB == nil || fields["kind"] == nil || fields["version"] == nil || fields["iotdb"] == nil {
			return connections.ErrInvalid
		}
		p.IoTDBOptions = *envelope.IoTDB
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if p.Kind == connections.HBase {
		var envelope engineOptionsEnvelope
		var fields map[string]json.RawMessage
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if raw == "" || !uniqueNativeAuthOptionsJSON(raw) || decoder.Decode(&envelope) != nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || envelope.Version != 1 || envelope.Kind != p.Kind || envelope.HBase == nil || fields["kind"] == nil || fields["version"] == nil || fields["hbase"] == nil {
			return connections.ErrInvalid
		}
		p.HBaseOptions = *envelope.HBase
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if p.Kind == connections.ClickHouse {
		var envelope engineOptionsEnvelope
		var fields map[string]json.RawMessage
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if raw == "" || !uniqueNativeAuthOptionsJSON(raw) || decoder.Decode(&envelope) != nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || envelope.Version != 1 || envelope.Kind != p.Kind || envelope.ClickHouse == nil || fields["kind"] == nil || fields["version"] == nil || fields["clickhouse"] == nil {
			return connections.ErrInvalid
		}
		p.ClickHouseOptions = *envelope.ClickHouse
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if p.Kind == connections.QuestDB {
		var envelope engineOptionsEnvelope
		var fields map[string]json.RawMessage
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.DisallowUnknownFields()
		if raw == "" || !uniqueNativeAuthOptionsJSON(raw) || decoder.Decode(&envelope) != nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || envelope.Version != 1 || envelope.Kind != p.Kind || envelope.QuestDB == nil || fields["kind"] == nil || fields["version"] == nil || fields["questdb"] == nil {
			return connections.ErrInvalid
		}
		p.QuestDBOptions = *envelope.QuestDB
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if raw != "" {
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &fields) != nil {
			return connections.ErrInvalid
		}
		for key := range fields {
			if p.Kind != connections.Turso && (strings.EqualFold(key, "milvus") || strings.EqualFold(key, "influxdb") || strings.EqualFold(key, "victoriametrics") || strings.EqualFold(key, "weaviate") || strings.EqualFold(key, "chromadb") || strings.EqualFold(key, "manticoresearch") || strings.EqualFold(key, "prestosql") || strings.EqualFold(key, "databend") || strings.EqualFold(key, "questdb") || strings.EqualFold(key, "tdengine") || strings.EqualFold(key, "iotdb") || strings.EqualFold(key, "hbase") || strings.EqualFold(key, "turso") || strings.EqualFold(key, "zookeeper") || strings.EqualFold(key, "mqtt") && p.Kind != connections.MQTT || strings.EqualFold(key, "nacos") && p.Kind != connections.Nacos) {
				return connections.ErrInvalid
			}
		}
	}
	if raw == "" {
		if p.Kind == connections.Turso {
			return connections.ErrInvalid
		}
		if p.Kind == connections.RQLite {
			return connections.ErrInvalid
		}
		if p.Kind == connections.H2 {
			return connections.ErrInvalid
		}
		if p.Kind == connections.SelectDB {
			p.SelectDBOptions = connections.SelectDBOptions{Version: 1, Catalog: "internal"}
		}
		if p.Kind == connections.Consul {
			return connections.ErrInvalid
		}
		if p.Kind == connections.Etcd {
			return connections.ErrInvalid
		}
		if p.Kind == connections.Neo4j {
			return connections.ErrInvalid
		}
		if p.Kind == connections.Qdrant {
			return connections.ErrInvalid
		}
		if p.Kind == connections.Meilisearch {
			return connections.ErrInvalid
		}
		if p.Kind == connections.CouchDB {
			return connections.ErrInvalid
		}
		if p.Kind == connections.Cassandra {
			return connections.ErrInvalid
		}
		if p.Kind == connections.Solr {
			return connections.ErrInvalid
		}
		if p.Kind == connections.Easysearch {
			return connections.ErrInvalid
		}
		if p.Kind == connections.Elasticsearch {
			return connections.ErrInvalid
		}
		if p.Kind == connections.Trino {
			p.TrinoOptions = connections.TrinoOptions{Version: 1}
		}
		if p.Kind == connections.StarRocks {
			p.StarRocksOptions = connections.StarRocksOptions{Version: 1, Catalog: "default_catalog"}
		}
		if p.Kind == connections.Doris {
			p.DorisOptions = connections.DorisOptions{Version: 1, Catalog: "internal"}
		}
		if p.Kind == connections.Dameng {
			return connections.ErrInvalid
		}
		if p.Kind == connections.GaussDB {
			p.GaussDBOptions = connections.DefaultGaussDBOptions()
		}
		if p.Kind == connections.Redis {
			p.RedisOptions = connections.DefaultRedisOptions()
		}
		if p.Kind == connections.MongoDB {
			p.MongoDBOptions = connections.DefaultMongoDBOptions()
		}
		if p.Kind == connections.Oracle {
			p.OracleOptions = connections.DefaultOracleOptions()
		}
		if p.Kind == connections.DuckDB {
			p.DuckDBOptions = connections.DefaultDuckDBOptions()
		}
		if p.Kind == connections.SQLServer {
			p.SQLServerOptions = connections.DefaultSQLServerOptions()
		}
		if p.Kind.IsPostgreSQLFamily() {
			p.PostgreSQLOptions = connections.DefaultPostgreSQLOptions()
		} else if p.Kind == connections.SQLite {
			p.SQLiteOptions, _ = connections.NormalizeSQLiteOptions(connections.SQLiteOptions{})
		}
		return nil
	}
	var envelope engineOptionsEnvelope
	if p.Kind == connections.Consul && (len(raw) > 128<<10 || !canonicalConsulSavedOptions(raw)) {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Etcd && (len(raw) > 128<<10 || !canonicalEtcdSavedOptions(raw)) {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Neo4j && !uniqueNativeAuthOptionsJSON(raw) {
		return connections.ErrInvalid
	}
	if (p.Kind == connections.Qdrant || p.Kind == connections.Meilisearch || p.Kind == connections.CouchDB || p.Kind == connections.Cassandra || p.Kind == connections.Solr || p.Kind == connections.Elasticsearch || p.Kind == connections.Easysearch) && !uniqueNativeAuthOptionsJSON(raw) {
		return connections.ErrInvalid
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if len(raw) > 128<<10 || decoder.Decode(&envelope) != nil || decoder.Decode(new(any)) != io.EOF || envelope.Version != 1 || envelope.Kind != p.Kind {
		return fmt.Errorf("invalid saved engine options")
	}
	if p.Kind == connections.RQLite {
		if !canonicalRQLiteSavedOptions(raw) || envelope.RQLite == nil || envelope.RQLite.Version != 1 {
			return connections.ErrInvalid
		}
		p.RQLiteOptions = *envelope.RQLite
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if p.Kind == connections.Turso {
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || fields["turso"] == nil || fields["kind"] == nil || fields["version"] == nil || !uniqueNativeAuthOptionsJSON(raw) || envelope.Turso == nil || envelope.Turso.Version != 1 {
			return connections.ErrInvalid
		}
		p.TursoOptions = *envelope.Turso
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	// Reject even a null RQLite member on another engine.
	var rqliteFields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &rqliteFields) != nil {
		return connections.ErrInvalid
	}
	for key := range rqliteFields {
		if strings.EqualFold(key, "rqlite") {
			return connections.ErrInvalid
		}
	}
	if p.Kind == connections.H2 {
		if !uniqueNativeAuthOptionsJSON(raw) || envelope.H2 == nil {
			return connections.ErrInvalid
		}
		// H2 has exactly one engine envelope; null foreign fields are rejected
		// as well as non-null options, without changing other engines' formats.
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || fields["kind"] == nil || fields["version"] == nil || fields["h2"] == nil {
			return connections.ErrInvalid
		}
		checked, err := connections.NormalizeH2Options(*envelope.H2)
		p.H2Options = checked
		return err
	}
	if p.Kind == connections.MQTT {
		var fields map[string]json.RawMessage
		if !uniqueNativeAuthOptionsJSON(raw) || envelope.MQTT == nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || fields["kind"] == nil || fields["version"] == nil || fields["mqtt"] == nil {
			return connections.ErrInvalid
		}
		p.MQTTOptions = *envelope.MQTT
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if p.Kind == connections.Nacos {
		var fields map[string]json.RawMessage
		if !uniqueNativeAuthOptionsJSON(raw) || envelope.Nacos == nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || fields["kind"] == nil || fields["version"] == nil || fields["nacos"] == nil {
			return connections.ErrInvalid
		}
		p.NacosOptions = *envelope.Nacos
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if p.Kind == connections.RabbitMQ {
		var fields map[string]json.RawMessage
		if !uniqueNativeAuthOptionsJSON(raw) || envelope.RabbitMQ == nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || fields["kind"] == nil || fields["version"] == nil || fields["rabbitmq"] == nil {
			return connections.ErrInvalid
		}
		p.RabbitMQOptions = *envelope.RabbitMQ
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if p.Kind == connections.Kafka {
		var fields map[string]json.RawMessage
		if !uniqueNativeAuthOptionsJSON(raw) || envelope.Kafka == nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || fields["kind"] == nil || fields["version"] == nil || fields["kafka"] == nil {
			return connections.ErrInvalid
		}
		p.KafkaOptions = *envelope.Kafka
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if p.Kind == connections.RocketMQ {
		var fields map[string]json.RawMessage
		if !uniqueNativeAuthOptionsJSON(raw) || envelope.RocketMQ == nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || fields["kind"] == nil || fields["version"] == nil || fields["rocketmq"] == nil {
			return connections.ErrInvalid
		}
		p.RocketMQOptions = *envelope.RocketMQ
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if p.Kind == connections.Pulsar {
		var fields map[string]json.RawMessage
		if !uniqueNativeAuthOptionsJSON(raw) || envelope.Pulsar == nil || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || fields["kind"] == nil || fields["version"] == nil || fields["pulsar"] == nil {
			return connections.ErrInvalid
		}
		p.PulsarOptions = *envelope.Pulsar
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}

	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &fields) != nil {
		return connections.ErrInvalid
	}
	for key := range fields {
		if strings.EqualFold(key, "h2") {
			return connections.ErrInvalid
		}
	}
	if p.Kind == connections.SelectDB {
		if !uniqueNativeAuthOptionsJSON(raw) || envelope.SelectDB == nil || envelope.SelectDB.Version != 1 || envelope.SelectDB.Catalog == "" {
			return connections.ErrInvalid
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &fields) != nil {
			return connections.ErrInvalid
		}
		for key := range fields {
			if key != "version" && key != "kind" && key != "selectdb" {
				return connections.ErrInvalid
			}
		}
		p.SelectDBOptions = *envelope.SelectDB
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.SelectDB != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Consul {
		if envelope.Consul == nil || (envelope.Consul.Version != 1 && envelope.Consul.Version != 2) {
			return connections.ErrInvalid
		}
		p.ConsulOptions = *envelope.Consul
		checked, e := connections.NormalizeProfile(*p)
		*p = checked
		return e
	}
	if envelope.Consul != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Etcd {
		if envelope.Etcd == nil || envelope.Etcd.Version != 1 {
			return connections.ErrInvalid
		}
		p.EtcdOptions = *envelope.Etcd
		checked, e := connections.NormalizeProfile(*p)
		*p = checked
		return e
	}
	if envelope.Etcd != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Neo4j {
		if !canonicalNeo4jSavedOptions(raw) || envelope.Neo4j == nil || envelope.Neo4j.Version != 1 {
			return connections.ErrInvalid
		}
		p.Neo4jOptions = *envelope.Neo4j
		checked, e := connections.NormalizeProfile(*p)
		*p = checked
		return e
	}
	if envelope.Neo4j != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Qdrant {
		if !canonicalQdrantSavedOptions(raw) || envelope.Qdrant == nil || envelope.Qdrant.Version != 1 {
			return connections.ErrInvalid
		}
		p.QdrantOptions = *envelope.Qdrant
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.Qdrant != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Meilisearch {
		if !canonicalMeilisearchSavedOptions(raw) || envelope.Meilisearch == nil || envelope.Meilisearch.Version != 1 {
			return connections.ErrInvalid
		}
		p.MeilisearchOptions = *envelope.Meilisearch
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.Meilisearch != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.CouchDB {
		if !canonicalCouchDBSavedOptions(raw) || envelope.CouchDB == nil || envelope.CouchDB.Version != 1 || envelope.CouchDB.Auth == "" {
			return connections.ErrInvalid
		}
		p.CouchDBOptions = *envelope.CouchDB
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.CouchDB != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Cassandra {
		if envelope.Cassandra == nil || envelope.Cassandra.Version != 1 || envelope.Cassandra.Auth == "" || envelope.Solr != nil || envelope.Easysearch != nil || envelope.Elasticsearch != nil || envelope.Trino != nil || envelope.StarRocks != nil || envelope.Doris != nil || envelope.Dameng != nil || envelope.GaussDB != nil || envelope.Redis != nil || envelope.MongoDB != nil || envelope.Oracle != nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		p.CassandraOptions = *envelope.Cassandra
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.Cassandra != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Solr {
		if envelope.Solr == nil || envelope.Solr.Version != 1 || envelope.Solr.ContextPath == "" || envelope.Easysearch != nil || envelope.Elasticsearch != nil || envelope.Trino != nil || envelope.StarRocks != nil || envelope.Doris != nil || envelope.Dameng != nil || envelope.GaussDB != nil || envelope.Redis != nil || envelope.MongoDB != nil || envelope.Oracle != nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		p.SolrOptions = *envelope.Solr
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.Solr != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Easysearch {
		if envelope.Easysearch == nil || envelope.Elasticsearch != nil || envelope.Trino != nil || envelope.StarRocks != nil || envelope.Doris != nil || envelope.Dameng != nil || envelope.GaussDB != nil || envelope.Redis != nil || envelope.MongoDB != nil || envelope.Oracle != nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		p.EasysearchOptions = *envelope.Easysearch
		if p.EasysearchOptions.Version != 1 {
			return connections.ErrInvalid
		}
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.Easysearch != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Elasticsearch {
		if envelope.Elasticsearch == nil || envelope.Trino != nil || envelope.StarRocks != nil || envelope.Doris != nil || envelope.Dameng != nil || envelope.GaussDB != nil || envelope.Redis != nil || envelope.MongoDB != nil || envelope.Oracle != nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		p.ElasticsearchOptions = *envelope.Elasticsearch
		if p.ElasticsearchOptions.Version != 1 {
			return connections.ErrInvalid
		}
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.Elasticsearch != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Trino {
		if envelope.Trino == nil || envelope.StarRocks != nil || envelope.Doris != nil || envelope.Dameng != nil || envelope.GaussDB != nil || envelope.Redis != nil || envelope.MongoDB != nil || envelope.Oracle != nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		p.TrinoOptions = *envelope.Trino
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.Trino != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.StarRocks {
		if envelope.StarRocks == nil || envelope.Doris != nil || envelope.Dameng != nil || envelope.GaussDB != nil || envelope.Redis != nil || envelope.MongoDB != nil || envelope.Oracle != nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		p.StarRocksOptions = *envelope.StarRocks
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.StarRocks != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Doris {
		if envelope.Doris == nil || envelope.Dameng != nil || envelope.GaussDB != nil || envelope.Redis != nil || envelope.MongoDB != nil || envelope.Oracle != nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		p.DorisOptions = *envelope.Doris
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.Doris != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Dameng {
		if envelope.Dameng == nil || envelope.GaussDB != nil || envelope.Redis != nil || envelope.MongoDB != nil || envelope.Oracle != nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		p.DamengOptions = *envelope.Dameng
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.Dameng != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.GaussDB {
		if envelope.GaussDB == nil || envelope.PostgreSQL == nil || envelope.Redis != nil || envelope.MongoDB != nil || envelope.Oracle != nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil {
			return connections.ErrInvalid
		}
		p.GaussDBOptions, p.PostgreSQLOptions = *envelope.GaussDB, *envelope.PostgreSQL
		checked, err := connections.NormalizeProfile(*p)
		*p = checked
		return err
	}
	if envelope.GaussDB != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Redis {
		if envelope.Redis == nil || envelope.MongoDB != nil || envelope.Oracle != nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		var err error
		p.RedisOptions, err = connections.NormalizeRedisOptions(*envelope.Redis)
		return err
	}
	if envelope.Redis != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.Oracle {
		if envelope.MongoDB != nil {
			return connections.ErrInvalid
		}
		if envelope.Oracle == nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		checked, err := connections.NormalizeOracleOptions(*envelope.Oracle)
		p.OracleOptions = checked
		return err
	}
	if p.Kind == connections.MongoDB {
		if envelope.MongoDB == nil || envelope.Oracle != nil || envelope.DuckDB != nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		var err error
		p.MongoDBOptions, err = connections.NormalizeMongoDBOptions(*envelope.MongoDB)
		return err
	}
	if envelope.MongoDB != nil {
		return connections.ErrInvalid
	}
	if envelope.Oracle != nil {
		return connections.ErrInvalid
	}
	if p.Kind == connections.DuckDB {
		if envelope.DuckDB == nil || envelope.SQLServer != nil || envelope.SQLite != nil || envelope.PostgreSQL != nil {
			return connections.ErrInvalid
		}
		checked, err := connections.NormalizeDuckDBOptions(*envelope.DuckDB)
		p.DuckDBOptions = checked
		return err
	}
	if envelope.DuckDB != nil {
		return connections.ErrInvalid
	}
	if p.Kind.IsPostgreSQLFamily() && envelope.PostgreSQL != nil && envelope.SQLite == nil {
		if envelope.SQLServer != nil {
			return connections.ErrInvalid
		}
		p.PostgreSQLOptions = *envelope.PostgreSQL
		checked, err := connections.NormalizePostgreSQLOptions(p.PostgreSQLOptions)
		p.PostgreSQLOptions = checked
		return err
	}
	if p.Kind == connections.SQLite && envelope.SQLite != nil && envelope.PostgreSQL == nil {
		if envelope.SQLServer != nil {
			return connections.ErrInvalid
		}
		p.SQLiteOptions = *envelope.SQLite
		checked, err := connections.NormalizeSQLiteOptions(p.SQLiteOptions)
		p.SQLiteOptions = checked
		return err
	}
	if p.Kind == connections.SQLServer && envelope.SQLServer != nil && envelope.SQLite == nil && envelope.PostgreSQL == nil {
		checked, err := connections.NormalizeSQLServerOptions(*envelope.SQLServer)
		p.SQLServerOptions = checked
		return err
	}
	if p.Kind == connections.ClickHouse && envelope.SQLite == nil && envelope.PostgreSQL == nil && envelope.SQLServer == nil {
		return nil
	}
	return fmt.Errorf("engine options do not match profile")
}

// The short-lived postgres and nebula kinds are read only at the storage
// boundary. Preserve the profile ID and verify the original envelope before
// returning the canonical product. The next update writes its canonical kind.
func decodeBasicOrAliasProfile(p *connections.Profile, raw string) error {
	var fields map[string]json.RawMessage
	var envelope engineOptionsEnvelope
	if !uniqueNativeAuthOptionsJSON(raw) || json.Unmarshal([]byte(raw), &fields) != nil ||
		fields["version"] == nil || fields["kind"] == nil || json.Unmarshal([]byte(raw), &envelope) != nil ||
		envelope.Version != 1 || envelope.Kind != p.Kind {
		return connections.ErrInvalid
	}
	profile := *p
	if profile.Kind == "postgres" {
		if len(fields) != 3 || fields["postgresql"] == nil || envelope.PostgreSQL == nil {
			return connections.ErrInvalid
		}
		profile.Kind = connections.PostgreSQL
		profile.PostgreSQLOptions = *envelope.PostgreSQL
	} else {
		if len(fields) != 2 {
			return connections.ErrInvalid
		}
		if profile.Kind == "nebula" {
			profile.Kind = connections.NebulaGraph
		}
	}
	checked, err := connections.NormalizeProfile(profile)
	if err == nil {
		*p = checked
	}
	return err
}
