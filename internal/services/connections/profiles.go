// Package connections manages non-secret connection profiles and configuration
// services independently of UI, persistence, and database drivers.
package connections

import (
	"errors"
	"time"
)

type Kind string

const (
	// Manticore uses an independent native provider.
	ManticoreSearch Kind = "manticoresearch"
	PrestoSQL       Kind = "prestosql"
	Databend        Kind = "databend"
	Access          Kind = "access"
	DB2             Kind = "db2"
	Xugu            Kind = "xugu"
	Vastbase        Kind = "vastbase"
	Cache           Kind = "cache"
	UXDB            Kind = "uxdb"
	Vertica         Kind = "vertica"
	HighGo          Kind = "highgo"
	GBase8a         Kind = "gbase8a"
	GBase8s         Kind = "gbase8s"
	GBase8c         Kind = "gbase8c"
	Oscar           Kind = "oscar"
	YashanDB        Kind = "yashandb"
	Kylin           Kind = "kylin"
	Phoenix         Kind = "phoenix"
	Dremio          Kind = "dremio"
	IRIS            Kind = "iris"
	Firebird        Kind = "firebird"
	ZooKeeper       Kind = "zookeeper"
	TDengine        Kind = "tdengine"
	IoTDB           Kind = "iotdb"
	HBase           Kind = "hbase"
	QuestDB         Kind = "questdb"
	RQLite          Kind = "rqlite"
	Turso           Kind = "turso"
	Consul          Kind = "consul"
	Etcd            Kind = "etcd"
	MySQL           Kind = "mysql"
	MariaDB         Kind = "mariadb"
	TiDB            Kind = "tidb"
	TDSQL           Kind = "tdsql"
	PolarDB         Kind = "polardb"
	GreatSQL        Kind = "greatsql"
	Dolt            Kind = "dolt"
	OceanBase       Kind = "oceanbase"
	PostgreSQL      Kind = "postgresql"
	Cloudberry      Kind = "cloudberry"
	OpenTenBase     Kind = "opentenbase"
	CockroachDB     Kind = "cockroachdb"
	KWDB            Kind = "kwdb"
	OpenGauss       Kind = "opengauss"
	GaussDB         Kind = "gaussdb"
	Kingbase        Kind = "kingbase"
	Dameng          Kind = "dameng"
	SQLite          Kind = "sqlite"
	ClickHouse      Kind = "clickhouse"
	Doris           Kind = "doris"
	SelectDB        Kind = "selectdb"
	StarRocks       Kind = "starrocks"
	Trino           Kind = "trino"
	Elasticsearch   Kind = "elasticsearch"
	Easysearch      Kind = "easysearch"
	Solr            Kind = "solr"
	Cassandra       Kind = "cassandra"
	CouchDB         Kind = "couchdb"
	Meilisearch     Kind = "meilisearch"
	Qdrant          Kind = "qdrant"
	VictoriaMetrics Kind = "victoriametrics"
	InfluxDB        Kind = "influxdb"
	InfluxDB3       Kind = "influxdb3"
	Milvus          Kind = "milvus"
	Weaviate        Kind = "weaviate"
	ChromaDB        Kind = "chromadb"
	Neo4j           Kind = "neo4j"
	SQLServer       Kind = "sqlserver"
	DuckDB          Kind = "duckdb"
	H2              Kind = "h2"
	Ignite          Kind = "ignite"
	Ignite3         Kind = "ignite3"
	Hive            Kind = "hive"
	Spark           Kind = "spark"
	Kyuubi          Kind = "kyuubi"
	Impala          Kind = "impala"
	NebulaGraph     Kind = "nebulagraph"
	Exasol          Kind = "exasol"
	Oracle          Kind = "oracle"
	MongoDB         Kind = "mongodb"
	Redis           Kind = "redis"
	DynamoDB        Kind = "dynamodb"
	MQTT            Kind = "mqtt"
	RabbitMQ        Kind = "rabbitmq"
	Kafka           Kind = "kafka"
	RocketMQ        Kind = "rocketmq"
	Pulsar          Kind = "pulsar"
	Nacos           Kind = "nacos"
)

// IsMySQLFamily identifies products sharing the MySQL client and connection
// settings. Product identity and capabilities remain separate.
func (k Kind) IsMySQLFamily() bool {
	switch k {
	case MySQL, MariaDB, TiDB, OceanBase, TDSQL, PolarDB, GreatSQL, Dolt:
		return true
	}
	return false
}

// IsNativeKV selects the native request document rather than a SQL editor.
func (k Kind) IsNativeKV() bool { return k == Etcd || k == Consul || k == ZooKeeper }

// IsIgnite identifies either wire-compatible product generation while keeping
// the profile kind distinct for driver selection and capability reporting.
func (k Kind) IsIgnite() bool { return k == Ignite || k == Ignite3 }

// IsPostgreSQLFamily identifies products sharing PostgreSQL wire transport and options.
func (k Kind) IsPostgreSQLFamily() bool {
	return k == PostgreSQL || k == Cloudberry || k == OpenTenBase || k == CockroachDB || k == KWDB || k == OpenGauss || k == GaussDB || k == Kingbase
}

// IsGaussFamily identifies native Gauss syntax and catalog rules. Each product
// retains its own connector, server identity, configuration and capabilities.
func (k Kind) IsGaussFamily() bool { return k == OpenGauss || k == GaussDB }

// IsRESTSearch identifies search products with native REST interfaces.
// Each product retains an independent client, identity and paging strategy.
func (k Kind) IsRESTSearch() bool { return k == Elasticsearch || k == Easysearch || k == Solr }

// IsREST selects native request presentation while preserving product families.
func (k Kind) IsREST() bool {
	return k.IsRESTSearch() || k == CouchDB || k == Meilisearch || k == Qdrant || k == ChromaDB || k == Weaviate || k == Milvus
}

var (
	ErrNotFound = errors.New("connection profile not found")
	ErrInvalid  = errors.New("invalid connection profile")
)

// Profile stores only public connection settings. Credentials are provided
// separately at connect time, never persisted in this record.
// ConnectionVariant is a named alternative settings set under one MySQL
// connection, not another top-level connection. Only non-secret fields persist.
type ConnectionVariant struct {
	Name          string
	Host          string
	Port          uint16
	Database      string
	Username      string
	TLSMode       string
	MySQLAdvanced MySQLAdvanced
}

type Profile struct {
	ManticoreOptions       ManticoreOptions
	PrestoSQLOptions       PrestoSQLOptions
	DatabendOptions        DatabendOptions
	AccessOptions          AccessOptions
	DB2Options             DB2Options
	SchemaAgentOptions     SchemaAgentOptions
	KylinOptions           KylinOptions
	PhoenixOptions         PhoenixOptions
	DremioOptions          DremioOptions
	IRISOptions            IRISOptions
	FirebirdOptions        FirebirdOptions
	ZooKeeperOptions       ZooKeeperOptions
	TDengineOptions        TDengineOptions
	IoTDBOptions           IoTDBOptions
	HBaseOptions           HBaseOptions
	ClickHouseOptions      ClickHouseOptions
	QuestDBOptions         QuestDBOptions
	RQLiteOptions          RQLiteOptions
	TursoOptions           TursoOptions
	H2Options              H2Options
	SelectDBOptions        SelectDBOptions
	ConsulOptions          ConsulOptions
	EtcdOptions            EtcdOptions
	Neo4jOptions           Neo4jOptions
	QdrantOptions          QdrantOptions
	VictoriaMetricsOptions VictoriaMetricsOptions
	InfluxDBOptions        InfluxDBOptions
	InfluxDB3Options       InfluxDB3Options
	MilvusOptions          MilvusOptions
	WeaviateOptions        WeaviateOptions
	ChromaOptions          ChromaOptions
	MeilisearchOptions     MeilisearchOptions
	CouchDBOptions         CouchDBOptions
	CassandraOptions       CassandraOptions
	SolrOptions            SolrOptions
	EasysearchOptions      EasysearchOptions
	ElasticsearchOptions   ElasticsearchOptions
	TrinoOptions           TrinoOptions
	StarRocksOptions       StarRocksOptions
	DorisOptions           DorisOptions
	DamengOptions          DamengOptions
	GaussDBOptions         GaussDBOptions
	RedisOptions           RedisOptions
	MongoDBOptions         MongoDBOptions
	DynamoDBOptions        DynamoDBOptions
	MQTTOptions            MQTTOptions
	RabbitMQOptions        RabbitMQOptions
	KafkaOptions           KafkaOptions
	RocketMQOptions        RocketMQOptions
	PulsarOptions          PulsarOptions
	NacosOptions           NacosOptions
	OracleOptions          OracleOptions
	SQLServerOptions       SQLServerOptions
	DuckDBOptions          DuckDBOptions
	PostgreSQLOptions      PostgreSQLOptions
	SQLiteOptions          SQLiteOptions
	ID                     int64
	Name                   string
	GroupName              string // Optional virtual navigation group; never a database name.
	Color                  string // Local fixed-palette accent; never sent to a database.
	Starred                bool   // Local navigation favorite; never sent to a database.
	Kind                   Kind
	Host                   string
	Port                   uint16
	Database               string
	Username               string
	TLSMode                string
	MySQLAdvanced          MySQLAdvanced
	Notes                  string
	Variants               []ConnectionVariant
	ActiveVariant          string // Empty selects the primary configuration.
	CreatedAt              time.Time
	UpdatedAt              time.Time
}
