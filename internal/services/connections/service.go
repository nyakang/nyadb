package connections

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Repository is the persistence boundary for non-secret connection profiles.
type Repository interface {
	Create(context.Context, Profile) (Profile, error)
	Get(context.Context, int64) (Profile, error)
	List(context.Context) ([]Profile, error)
	Update(context.Context, Profile) (Profile, error)
	Delete(context.Context, int64) error
}

type Service struct{ repository Repository }

func NewService(repository Repository) *Service { return &Service{repository: repository} }

func (s *Service) List(ctx context.Context) ([]Profile, error) { return s.repository.List(ctx) }
func (s *Service) Get(ctx context.Context, id int64) (Profile, error) {
	return s.repository.Get(ctx, id)
}
func (s *Service) Create(ctx context.Context, p Profile) (Profile, error) {
	return s.repository.Create(ctx, p)
}
func (s *Service) Update(ctx context.Context, p Profile) (Profile, error) {
	return s.repository.Update(ctx, p)
}
func (s *Service) Delete(ctx context.Context, id int64) error { return s.repository.Delete(ctx, id) }

// Duplicate clones only connection metadata and intentionally never credentials.
func (s *Service) Duplicate(ctx context.Context, id int64, name string) (Profile, error) {
	p, err := s.repository.Get(ctx, id)
	if err != nil {
		return Profile{}, err
	}
	p.ID = 0
	p.Name = strings.TrimSpace(name)
	p.CreatedAt = p.CreatedAt.UTC()
	p.UpdatedAt = p.UpdatedAt.UTC()
	if p.Name == "" {
		return Profile{}, fmt.Errorf("%w: duplicate name required", ErrInvalid)
	}
	return s.repository.Create(ctx, p)
}

// Defaults are UI-independent initial values, not connection attempts.
func Defaults(kind Kind) (Profile, error) {
	switch kind {
	case ManticoreSearch:
		return Profile{Kind: ManticoreSearch, Host: "localhost", Port: 9306, Database: "Manticore", TLSMode: "disable", ManticoreOptions: DefaultManticoreOptions()}, nil
	case PrestoSQL:
		return Profile{Kind: PrestoSQL, Host: "localhost", Port: 8080, Username: "prestosql", TLSMode: "disable", PrestoSQLOptions: DefaultPrestoSQLOptions()}, nil
	case Access:
		return Profile{Kind: Access, AccessOptions: AccessOptions{Version: 1, ConnectTimeoutSeconds: 30}}, nil
	case DB2:
		return Profile{Kind: DB2, Host: "localhost", Port: 50000, Username: "db2inst1", TLSMode: "disable", DB2Options: DB2Options{packageConnectionOptions: packageConnectionOptions{Version: 1, ConnectTimeoutSeconds: 30}}}, nil
	case Xugu, YashanDB, Oscar, Vastbase, GBase8a, GBase8s, GBase8c, HighGo, UXDB, Cache, Vertica:
		desc, _ := Describe(kind)
		p := Profile{Kind: kind, Host: "localhost", Port: desc.DefaultPort, SchemaAgentOptions: SchemaAgentOptions{packageConnectionOptions: packageConnectionOptions{Version: 1, ConnectTimeoutSeconds: 30}}}
		if modes := kind.SchemaAgentTLSModes(); len(modes) > 0 {
			p.TLSMode = modes[0]
		}
		switch kind {
		case Vastbase:
			p.Username = "vastbase"
		case Cache:
			p.Username = "_SYSTEM"
		case UXDB:
			p.Username = "uxdb"
		case Vertica:
			p.Username = "dbadmin"
		case HighGo:
			p.Username = "highgo"
		case GBase8a, GBase8s:
			p.Username = "gbasedbt"
		case GBase8c:
			p.Username = "gbase"
		case Oscar:
			p.Username = "SYSDBA"
		case YashanDB:
			p.Username = "sys"
		}
		return p, nil
	case Kylin:
		return Profile{Kind: Kylin, Host: "localhost", Port: 7070, Username: "ADMIN", KylinOptions: KylinOptions{Version: 1, ConnectTimeoutSeconds: 30}}, nil
	case Phoenix:
		var a PhoenixOptions
		a.Version, a.Mode, a.ConnectTimeoutSeconds = 1, PhoenixDirect, 120
		return Profile{Kind: Phoenix, Host: "localhost", Port: 2181, PhoenixOptions: a}, nil
	case Dremio:
		var a DremioOptions
		a.Version, a.Mode, a.ConnectTimeoutSeconds = 1, DremioLegacy, 60
		return Profile{Kind: Dremio, Host: "localhost", Port: 31010, Database: "DREMIO", DremioOptions: a}, nil
	case IRIS:
		return Profile{Kind: IRIS, Host: "localhost", Port: 1972, Database: "USER", Username: "_SYSTEM", IRISOptions: IRISOptions{Version: 1, ConnectTimeoutSeconds: 30}}, nil
	case Firebird:
		return Profile{Kind: Firebird, Host: "localhost", Port: 3050, Username: "SYSDBA", FirebirdOptions: DefaultFirebirdOptions()}, nil
	case Databend:
		return Profile{Kind: Databend, Host: "localhost", Port: 8000, Username: "databend", Database: "default", TLSMode: "disable", DatabendOptions: DefaultDatabendOptions()}, nil
	case ZooKeeper:
		return Profile{Kind: ZooKeeper, Host: "localhost", Port: 2181, TLSMode: "disable", ZooKeeperOptions: DefaultZooKeeperOptions()}, nil
	case TDengine:
		return Profile{Kind: TDengine, Host: "localhost", Port: 6041, Username: "root", TLSMode: "disable", TDengineOptions: DefaultTDengineOptions()}, nil
	case IoTDB:
		return Profile{Kind: IoTDB, Host: "localhost", Port: 6667, Database: "root", Username: "root", TLSMode: "disable", IoTDBOptions: DefaultIoTDBOptions()}, nil
	case HBase:
		return Profile{Kind: HBase, Host: "localhost", Port: 8080, TLSMode: "disable", HBaseOptions: DefaultHBaseOptions()}, nil
	case QuestDB:
		return Profile{Kind: QuestDB, Host: "localhost", Port: 8812, Database: "qdb", Username: "questdb", TLSMode: "disable", QuestDBOptions: DefaultQuestDBOptions()}, nil
	case RQLite:
		return Profile{Kind: RQLite, Host: "localhost", Port: 4001, Database: "main", TLSMode: "disable", RQLiteOptions: DefaultRQLiteOptions()}, nil
	case Turso:
		return Profile{Kind: Turso, Host: "localhost", Port: 443, TLSMode: "require", TursoOptions: DefaultTursoOptions()}, nil
	case H2:
		return Profile{Kind: H2, Username: "sa", H2Options: DefaultH2Options()}, nil
	case Ignite:
		return Profile{Kind: Ignite, Host: "localhost", Port: 10800, Database: "PUBLIC", Username: "ignite", TLSMode: "disable"}, nil
	case Ignite3:
		return Profile{Kind: Ignite3, Host: "localhost", Port: 10800, Database: "PUBLIC", Username: "ignite", TLSMode: "disable"}, nil
	case Hive:
		return Profile{Kind: Hive, Host: "localhost", Port: 10000, Database: "default", Username: "hive", TLSMode: "disable"}, nil
	case Impala:
		return Profile{Kind: Impala, Host: "localhost", Port: 21050, Database: "default", TLSMode: "disable"}, nil
	case Kyuubi:
		return Profile{Kind: Kyuubi, Host: "localhost", Port: 10009, Database: "default", TLSMode: "disable"}, nil
	case Spark:
		return Profile{Kind: Spark, Host: "localhost", Port: 10001, Database: "default", Username: "spark", TLSMode: "disable"}, nil
	case NebulaGraph:
		return Profile{Kind: NebulaGraph, Host: "localhost", Port: 9669, Database: "default_space", Username: "root", TLSMode: "disable"}, nil
	case Exasol:
		return Profile{Kind: Exasol, Host: "localhost", Port: 8563, Database: "EXA_DB", Username: "sys", TLSMode: "require"}, nil
	case Consul:
		return Profile{Kind: Consul, Host: "localhost", Port: 8500, TLSMode: "disable", ConsulOptions: DefaultConsulOptions()}, nil
	case Etcd:
		return Profile{Kind: Etcd, Host: "localhost", Port: 2379, TLSMode: "disable", EtcdOptions: DefaultEtcdOptions()}, nil
	case Neo4j:
		return Profile{Kind: Neo4j, Host: "localhost", Port: 7687, Database: "neo4j", Username: "neo4j", TLSMode: "disable", Neo4jOptions: DefaultNeo4jOptions()}, nil
	case VictoriaMetrics:
		return Profile{Kind: VictoriaMetrics, Host: "localhost", Port: 8428, TLSMode: "disable", VictoriaMetricsOptions: DefaultVictoriaMetricsOptions()}, nil
	case InfluxDB:
		return Profile{Kind: InfluxDB, Host: "localhost", Port: 8086, TLSMode: "disable", InfluxDBOptions: DefaultInfluxDBOptions()}, nil
	case InfluxDB3:
		return Profile{Kind: InfluxDB3, Host: "localhost", Port: 8181, TLSMode: "disable", InfluxDB3Options: DefaultInfluxDB3Options()}, nil
	case Milvus:
		return Profile{Kind: Milvus, Host: "localhost", Port: 19530, Database: "default", TLSMode: "disable", MilvusOptions: DefaultMilvusOptions()}, nil
	case Weaviate:
		return Profile{Kind: Weaviate, Host: "localhost", Port: 8080, TLSMode: "disable", WeaviateOptions: DefaultWeaviateOptions()}, nil
	case ChromaDB:
		return Profile{Kind: ChromaDB, Host: "localhost", Port: 8000, Username: "default_tenant", Database: "default_database", TLSMode: "disable", ChromaOptions: DefaultChromaOptions()}, nil
	case Qdrant:
		return Profile{Kind: Qdrant, Host: "localhost", Port: 6333, TLSMode: "disable", QdrantOptions: DefaultQdrantOptions()}, nil
	case CouchDB:
		return Profile{Kind: CouchDB, Host: "localhost", Port: 5984, TLSMode: "disable", CouchDBOptions: DefaultCouchDBOptions()}, nil
	case Meilisearch:
		return Profile{Kind: Meilisearch, Host: "localhost", Port: 7700, TLSMode: "disable", MeilisearchOptions: DefaultMeilisearchOptions()}, nil
	case Cassandra:
		return Profile{Kind: Cassandra, Host: "localhost", Port: 9042, TLSMode: "verify-full", CassandraOptions: DefaultCassandraOptions()}, nil
	case Solr:
		return Profile{Kind: Solr, Host: "localhost", Port: 8983, TLSMode: "verify-full", SolrOptions: DefaultSolrOptions()}, nil
	case Easysearch:
		return Profile{Kind: Easysearch, Host: "localhost", Port: 9200, Username: "admin", TLSMode: "verify-full", EasysearchOptions: DefaultEasysearchOptions()}, nil
	case Elasticsearch:
		return Profile{Kind: Elasticsearch, Host: "localhost", Port: 9200, Username: "elastic", TLSMode: "verify-full", ElasticsearchOptions: DefaultElasticsearchOptions()}, nil
	case Trino:
		a, err := NormalizeTrinoOptions(TrinoOptions{Version: 1})
		return Profile{Kind: Trino, Host: "localhost", Port: 8080, Username: "trino", TLSMode: "verify-full", TrinoOptions: a}, err
	case StarRocks:
		return Profile{Kind: StarRocks, Host: "localhost", Port: 9030, Username: "root", TLSMode: "verify-full", StarRocksOptions: StarRocksOptions{Version: 1, Catalog: "default_catalog"}}, nil
	case Doris:
		return Profile{Kind: Doris, Host: "localhost", Port: 9030, Username: "root", TLSMode: "verify-full", DorisOptions: DorisOptions{Version: 1, Catalog: "internal"}}, nil
	case SelectDB:
		return Profile{Kind: SelectDB, Host: "localhost", Port: 9030, Username: "root", TLSMode: "verify-full", SelectDBOptions: SelectDBOptions{Version: 1, Catalog: "internal"}}, nil
	case Dameng:
		return Profile{Kind: Dameng, Host: "localhost", Port: 5236, Database: "DAMENG", Username: "SYSDBA", TLSMode: "verify-full", DamengOptions: DefaultDamengOptions()}, nil
	case Redis:
		return Profile{Kind: Redis, Host: "localhost", Port: 6379, Database: "0", TLSMode: "disable", RedisOptions: DefaultRedisOptions()}, nil
	case Oracle:
		return Profile{Kind: Oracle, Host: "localhost", Port: 1521, Database: "XEPDB1", Username: "", TLSMode: "disable", OracleOptions: DefaultOracleOptions()}, nil
	case MongoDB:
		return Profile{Kind: MongoDB, Host: "localhost", Port: 27017, MongoDBOptions: DefaultMongoDBOptions(), TLSMode: "disable"}, nil
	case DynamoDB:
		return Profile{Kind: DynamoDB, Host: "dynamodb.us-east-1.amazonaws.com", Port: 443, Database: "us-east-1", TLSMode: "verify-full", DynamoDBOptions: DefaultDynamoDBOptions()}, nil
	case MQTT:
		return Profile{Kind: MQTT, Host: "localhost", Port: 1883, TLSMode: "disable", MQTTOptions: DefaultMQTTOptions()}, nil
	case RabbitMQ:
		return Profile{Kind: RabbitMQ, Host: "localhost", Port: 5672, Username: "guest", TLSMode: "disable", RabbitMQOptions: DefaultRabbitMQOptions()}, nil
	case Kafka:
		return Profile{Kind: Kafka, Host: "localhost", Port: 9092, TLSMode: "disable", KafkaOptions: DefaultKafkaOptions()}, nil
	case RocketMQ:
		return Profile{Kind: RocketMQ, Host: "localhost", Port: 9876, TLSMode: "disable", RocketMQOptions: DefaultRocketMQOptions()}, nil
	case Pulsar:
		return Profile{Kind: Pulsar, Host: "localhost", Port: 6650, TLSMode: "disable", PulsarOptions: DefaultPulsarOptions()}, nil
	case Nacos:
		return Profile{Kind: Nacos, Host: "localhost", Port: 8848, TLSMode: "disable", NacosOptions: DefaultNacosOptions()}, nil
	case DuckDB:
		return Profile{Kind: DuckDB, Database: ":memory:", DuckDBOptions: DefaultDuckDBOptions()}, nil
	case SQLServer:
		return Profile{Kind: SQLServer, Host: "localhost", Port: 1433, Database: "master", Username: "sa", TLSMode: "verify-full", SQLServerOptions: DefaultSQLServerOptions()}, nil
	case MySQL, MariaDB, TDSQL, PolarDB, GreatSQL, Dolt:
		return Profile{Kind: kind, Host: "localhost", Port: 3306, Username: "root", MySQLAdvanced: DefaultMySQLAdvanced()}, nil
	case OceanBase:
		return Profile{Kind: kind, Host: "localhost", Port: 2881, Username: "root@test", MySQLAdvanced: DefaultMySQLAdvanced()}, nil
	case TiDB:
		return Profile{Kind: kind, Host: "localhost", Port: 4000, Username: "root", MySQLAdvanced: DefaultMySQLAdvanced()}, nil
	case CockroachDB:
		return Profile{Kind: CockroachDB, Host: "localhost", Port: 26257, Database: "defaultdb", Username: "root", TLSMode: "verify-full", PostgreSQLOptions: DefaultPostgreSQLOptions()}, nil
	case KWDB:
		return Profile{Kind: KWDB, Host: "localhost", Port: 26257, Database: "defaultdb", Username: "root", TLSMode: "disable", PostgreSQLOptions: DefaultPostgreSQLOptions()}, nil
	case OpenGauss:
		return Profile{Kind: OpenGauss, Host: "localhost", Port: 5432, Database: "postgres", Username: "gaussdb", TLSMode: "verify-full", PostgreSQLOptions: DefaultPostgreSQLOptions()}, nil
	case GaussDB:
		return Profile{Kind: GaussDB, Host: "localhost", Port: 5432, Database: "postgres", Username: "gaussdb", TLSMode: "verify-full", PostgreSQLOptions: DefaultPostgreSQLOptions(), GaussDBOptions: DefaultGaussDBOptions()}, nil
	case Kingbase:
		return Profile{Kind: Kingbase, Host: "localhost", Port: 54321, Database: "test", Username: "system", TLSMode: "verify-full", PostgreSQLOptions: DefaultPostgreSQLOptions()}, nil
	case PostgreSQL:
		return Profile{Kind: PostgreSQL, Host: "localhost", Port: 5432, Database: "postgres", Username: "postgres", PostgreSQLOptions: DefaultPostgreSQLOptions()}, nil
	case Cloudberry:
		return Profile{Kind: kind, Host: "localhost", Port: 5432, Database: "postgres", Username: "postgres", PostgreSQLOptions: DefaultPostgreSQLOptions()}, nil
	case OpenTenBase:
		return Profile{Kind: kind, Host: "localhost", Port: 11000, Database: "postgres", Username: "opentenbase", PostgreSQLOptions: DefaultPostgreSQLOptions()}, nil
	case SQLite:
		return Profile{Kind: SQLite, SQLiteOptions: DefaultSQLiteOptions()}, nil
	case ClickHouse:
		return Profile{Kind: ClickHouse, Host: "localhost", Port: 9000, Database: "default", Username: "default", TLSMode: "disable"}, nil
	default:
		return Profile{}, errors.Join(ErrInvalid, fmt.Errorf("unsupported connection type"))
	}
}
