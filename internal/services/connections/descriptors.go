package connections

import "github.com/nyakang/nyadb/internal/db/contract"

// Descriptor is a value snapshot. It contains no clients, credentials or maps.
type Descriptor struct {
	Kind                                   Kind
	Label, ClientFamily, FormKind, Dialect string
	DefaultPort                            uint16
	Capabilities                           contract.Capabilities
}

func Describe(kind Kind) (Descriptor, bool) {
	switch kind {
	case ManticoreSearch:
		return Descriptor{kind, "Manticore Search", "manticore", "server", "mysql", 9306, contract.Capabilities{Query: true, Metadata: true, EditableTables: true, Count: true, FieldChunks: true, Export: true, JSONL: true, DesignTables: true, Objects: true}}, true
	case PrestoSQL:
		return Descriptor{kind, "PrestoSQL", "prestosql", "server", "trino", 8080, contract.Capabilities{Query: true, Metadata: true, Schemas: true, EditableTables: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case Access:
		return Descriptor{kind, "Microsoft Access", "access", "file", "access", 0, contract.Capabilities{Query: true, Metadata: true, Objects: true, Count: true, EditableTables: true, Import: true}}, true
	case DB2:
		return Descriptor{kind, "IBM Db2", "db2", "server", "db2", 50000, contract.Capabilities{Query: true, Explain: true, Import: true, Metadata: true, Schemas: true, Objects: true, Count: true, EditableTables: true}}, true
	case Xugu:
		return Descriptor{kind, "虚谷 XuguDB", "xugu", "server", "xugu", 5138, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, EditableTables: true}}, true
	case Vastbase:
		return Descriptor{kind, "海量 Vastbase", "vastbase", "server", "vastbase", 5432, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, EditableTables: true}}, true
	case Cache:
		return Descriptor{kind, "InterSystems Caché", "cache", "server", "cache", 1972, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, EditableTables: true}}, true
	case UXDB:
		return Descriptor{kind, "优炫 UXDB", "uxdb", "server", "uxdb", 52025, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true}}, true
	case Vertica:
		return Descriptor{kind, "Vertica", "vertica", "server", "vertica", 5433, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, EditableTables: true}}, true
	case HighGo:
		return Descriptor{kind, "瀚高 HighGo", "highgo", "server", "highgo", 5866, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, EditableTables: true, Import: true}}, true
	case GBase8a:
		return Descriptor{kind, "南大通用 GBase 8a", "gbase8a", "server", "gbase8a", 5258, contract.Capabilities{Query: true, Metadata: true, Count: true}}, true
	case GBase8s:
		return Descriptor{kind, "南大通用 GBase 8s", "gbase8s", "server", "gbase8s", 9088, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, EditableTables: true}}, true
	case GBase8c:
		return Descriptor{kind, "南大通用 GBase 8c", "gbase8c", "server", "gbase8c", 5432, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, EditableTables: true}}, true
	case Oscar:
		return Descriptor{kind, "神通 OSCAR", "oscar", "server", "oscar", 2003, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, EditableTables: true}}, true
	case YashanDB:
		return Descriptor{kind, "崖山 YashanDB", "yashandb", "server", "yashandb", 1688, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, EditableTables: true, Import: true}}, true
	case Kylin:
		return Descriptor{kind, "Apache Kylin", "kylin", "server", "kylin", 7070, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true}}, true
	case Phoenix:
		return Descriptor{kind, "Apache Phoenix", "phoenix", "server", "phoenix", 2181, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true}}, true
	case Dremio:
		return Descriptor{kind, "Dremio", "dremio", "server", "dremio", 31010, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true}}, true
	case IRIS:
		return Descriptor{kind, "InterSystems IRIS", "iris", "server", "iris", 1972, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Objects: true, Count: true, EditableTables: true}}, true
	case Firebird:
		return Descriptor{kind, "Firebird", "firebird", "server", "firebird", 3050, contract.Capabilities{Query: true, Metadata: true, EditableTables: true, Count: true, FieldChunks: true, Export: true}}, true
	case Databend:
		return Descriptor{kind, "Databend", "databend", "server", "databend", 8000, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Objects: true, EditableTables: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case TDengine:
		return Descriptor{kind, "TDengine", "tdengine", "server", "tdengine", 6041, contract.Capabilities{Query: true, Metadata: true, EditableTables: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case HBase:
		return Descriptor{kind, "Apache HBase", "hbase", "server", "", 8080, contract.Capabilities{Metadata: true, Objects: true, EditableTables: true}}, true
	case IoTDB:
		// IoTDB Table dialect exposes native row mutations. Tree dialect keeps
		// the capability disabled at the session boundary because its runtime
		// does not publish a Saver.
		return Descriptor{kind, "Apache IoTDB", "iotdb", "server", "iotdb", 6667, contract.Capabilities{Query: true, Metadata: true, Objects: true, EditableTables: true, Explain: true, Export: true, JSONL: true}}, true
	case QuestDB:
		return Descriptor{kind, "QuestDB", "questdb", "server", "questdb", 8812, contract.Capabilities{Query: true, Metadata: true, Objects: true, EditableTables: true, Count: true, Export: true, JSONL: true, Explain: true}}, true
	case RQLite:
		return Descriptor{kind, "RQLite", "rqlite", "rqlite", "sqlite", 4001, contract.Capabilities{Query: true, Metadata: true, EditableTables: true, Import: true, Keyset: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true, DesignTables: true, Objects: true}}, true
	case Turso:
		return Descriptor{kind, "Turso", "turso", "server", "sqlite", 443, contract.Capabilities{Query: true, Metadata: true, Objects: true, EditableTables: true, Count: true, Export: true, JSONL: true, DesignTables: true}}, true
	case H2:
		return Descriptor{kind, "H2", "h2", "h2", "h2", 9092, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case Ignite:
		return Descriptor{kind, "Apache Ignite", "ignite", "server", "ignite", 10800, contract.Capabilities{Query: true, Metadata: true, Schemas: true, EditableTables: true, Count: true, Export: true, JSONL: true}}, true
	case Ignite3:
		return Descriptor{kind, "Apache Ignite 3", "ignite3", "server", "ignite3", 10800, contract.Capabilities{Query: true, Metadata: true, Schemas: true, EditableTables: true, Count: true, Export: true, JSONL: true}}, true
	case Hive:
		return Descriptor{kind, "Apache Hive", "hive", "server", "hive", 10000, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case Impala:
		return Descriptor{kind, "Apache Impala", "impala", "server", "impala", 21050, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true}}, true
	case Kyuubi:
		return Descriptor{kind, "Apache Kyuubi", "kyuubi", "server", "spark", 10009, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true}}, true
	case Spark:
		return Descriptor{kind, "Apache Spark SQL", "spark", "server", "spark", 10001, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case NebulaGraph:
		return Descriptor{kind, "NebulaGraph", "nebula", "server", "ngql", 9669, contract.Capabilities{Query: true, Metadata: true, Objects: true, Export: true, JSONL: true}}, true
	case Exasol:
		return Descriptor{kind, "Exasol", "exasol", "server", "exasol", 8563, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case Consul:
		return Descriptor{kind, "Consul", "consul", "server", "", 8500, contract.Capabilities{KeyValues: true, Metadata: true, EditableTables: true, Keyset: true, Count: true, FieldChunks: true, Export: true}}, true
	case ZooKeeper:
		return Descriptor{kind, "ZooKeeper", "zookeeper", "server", "", 2181, contract.Capabilities{KeyValues: true, Export: true}}, true
	case Etcd:
		return Descriptor{kind, "etcd", "etcd", "server", "", 2379, contract.Capabilities{KeyValues: true, Metadata: true, Keyset: true, Count: true, FieldChunks: true, EditableTables: true, Export: true}}, true
	case Neo4j:
		return Descriptor{kind, "Neo4j", "neo4j", "server", "cypher", 7687, contract.Capabilities{GraphExchange: true, EditableTables: true, Import: true, Query: true, Metadata: true, Documents: true, Keyset: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case VictoriaMetrics:
		return Descriptor{kind, "VictoriaMetrics", "victoriametrics", "server", "victoriametrics", 8428, contract.Capabilities{Query: true, Metadata: true, Objects: true, Documents: true, Count: true, FieldChunks: true, Export: true}}, true
	case InfluxDB:
		return Descriptor{kind, "InfluxDB", "influxdb", "server", "influxql", 8086, contract.Capabilities{Query: true, Metadata: true, Objects: true, Documents: true, Count: true, FieldChunks: true, Export: true}}, true
	case InfluxDB3:
		return Descriptor{kind, "InfluxDB 3", "influxdb3", "server", "influxdb3", 8181, contract.Capabilities{Query: true, Metadata: true, Objects: true, Documents: true, Count: true, FieldChunks: true, Export: true}}, true
	case Milvus:
		return Descriptor{kind, "Milvus", "milvus", "server", "milvus", 19530, contract.Capabilities{Query: true, Metadata: true, Objects: true, Documents: true, Count: true, FieldChunks: true, EditableTables: true}}, true
	case Weaviate:
		return Descriptor{kind, "Weaviate", "weaviate", "server", "weaviate", 8080, contract.Capabilities{Query: true, Metadata: true, Objects: true, Documents: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case ChromaDB:
		return Descriptor{kind, "ChromaDB", "chromadb", "server", "chromadb", 8000, contract.Capabilities{Query: true, Metadata: true, Objects: true, Documents: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case Qdrant:
		return Descriptor{kind, "Qdrant", "qdrant", "server", "qdrant", 6333, contract.Capabilities{Import: true, EditableTables: true, Query: true, Metadata: true, Documents: true, Keyset: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case Meilisearch:
		return Descriptor{kind, "Meilisearch", "meilisearch", "server", "meilisearch", 7700, contract.Capabilities{EditableTables: true, Objects: true, Documents: true, Query: true, Metadata: true, Count: true, FieldChunks: true, Export: true, JSONL: true, Import: true}}, true
	case CouchDB:
		return Descriptor{kind, "Apache CouchDB", "couchdb", "server", "couchdb", 5984, contract.Capabilities{Objects: true, Documents: true, Query: true, Metadata: true, Keyset: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case Cassandra:
		return Descriptor{kind, "Apache Cassandra", "cassandra", "server", "cassandra", 9042, contract.Capabilities{Objects: true, Query: true, Metadata: true, Keyset: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case Solr:
		return Descriptor{kind, "Apache Solr", "solr", "server", "solr", 8983, contract.Capabilities{Objects: true, Documents: true, Query: true, Metadata: true, EditableTables: true, Keyset: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case Easysearch:
		return Descriptor{kind, "Easysearch", "easysearch", "server", "easysearch", 9200, contract.Capabilities{Documents: true, Query: true, Metadata: true, EditableTables: true, Keyset: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case Elasticsearch:
		return Descriptor{kind, "Elasticsearch", "elasticsearch", "server", "elasticsearch", 9200, contract.Capabilities{Documents: true, Query: true, Metadata: true, EditableTables: true, Keyset: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case Trino:
		return Descriptor{kind, "Trino", "trino", "server", "trino", 8080, contract.Capabilities{Query: true, Metadata: true, Schemas: true, EditableTables: true, Count: true, Export: true, JSONL: true, Explain: true}}, true
	case StarRocks:
		return Descriptor{kind, "StarRocks", "starrocks", "server", "mysql", 9030, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, Export: true, JSONL: true, Explain: true}}, true
	case Doris:
		return Descriptor{kind, "Apache Doris", "doris", "server", "mysql", 9030, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, Export: true, JSONL: true, Explain: true}}, true
	case SelectDB:
		return Descriptor{kind, "SelectDB", "selectdb", "server", "mysql", 9030, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Count: true, Export: true, JSONL: true, Explain: true}}, true
	case Dameng:
		return Descriptor{kind, "达梦", "dameng", "server", "dameng", 5236, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Count: true, Keyset: true, FieldChunks: true, Export: true, JSONL: true, Import: true}}, true
	case Redis:
		return Descriptor{kind, "Redis", "redis", "server", "redis", 6379, contract.Capabilities{KeyValues: true, Query: true, Metadata: true, EditableTables: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case MongoDB:
		return Descriptor{kind, "MongoDB", "mongodb", "server", "mongodb", 27017, contract.Capabilities{Documents: true, Query: true, Metadata: true, EditableTables: true, Count: true, FieldChunks: true, Export: true, JSONL: true}}, true
	case DynamoDB:
		return Descriptor{kind, "Amazon DynamoDB", "dynamodb", "server", "dynamodb", 443, contract.Capabilities{Query: true, Objects: true, Documents: true, Metadata: true, EditableTables: true, Count: true, FieldChunks: true}}, true
	case Oracle:
		return Descriptor{kind, "Oracle", "oracle", "server", "oracle", 1521, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Explain: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true, Import: true}}, true
	case DuckDB:
		return Descriptor{kind, "DuckDB", "duckdb", "file", "duckdb", 0, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Explain: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true, Import: true}}, true
	case SQLServer:
		return Descriptor{kind, "SQL Server", "sqlserver", "server", "tsql", 1433, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Explain: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true, Import: true}}, true
	case MySQL:
		return Descriptor{kind, "MySQL", "mysql", "server", "mysql", 3306, contract.Capabilities{Objects: true, Maintenance: true, Accounts: true, Restore: true, DesignViews: true, Query: true, Metadata: true, Transactions: true, EditableTables: true, Explain: true, DesignTables: true, Import: true, Backup: true, Keyset: true, Count: true, FieldChunks: true, Analysis: true, Export: true}}, true
	case MariaDB:
		d, _ := Describe(MySQL)
		d.Kind, d.Label = kind, "MariaDB"
		// Account administration currently targets MySQL's system tables and
		// authentication plugins; MariaDB does not share that contract.
		d.Capabilities.Accounts = false
		return d, true
	case TiDB:
		d, _ := Describe(MySQL)
		d.Kind, d.Label, d.DefaultPort = kind, "TiDB", 4000
		return d, true
	case TDSQL, PolarDB, GreatSQL, Dolt:
		d, _ := Describe(MySQL)
		d.Kind = kind
		switch kind {
		case TDSQL:
			d.Label = "TDSQL"
		case PolarDB:
			d.Label = "PolarDB"
		case GreatSQL:
			d.Label = "GreatSQL"
		case Dolt:
			d.Label = "Dolt"
		}
		// Compatible SQL and data features share the MySQL executor. Product
		// administration and backup contracts require separate verification.
		d.Capabilities.Accounts = false
		d.Capabilities.Backup = false
		d.Capabilities.Restore = false
		d.Capabilities.Maintenance = false
		return d, true
	case OceanBase:
		return Descriptor{kind, "OceanBase", "mysql", "server", "mysql", 2881, contract.Capabilities{Objects: true, DesignViews: true, Maintenance: true, Explain: true, Query: true, Metadata: true, Transactions: true, EditableTables: true, Count: true, FieldChunks: true, Analysis: true, Export: true, Import: true, Keyset: true}}, true
	case CockroachDB:
		return Descriptor{kind, "CockroachDB", "postgres", "server", "postgres", 26257, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Explain: true, Import: true, Keyset: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true}}, true
	case KWDB:
		return Descriptor{kind, "KWDB", "postgres", "server", "kwdb", 26257, contract.Capabilities{Objects: true, Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, DesignTables: true, Import: true, Keyset: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true}}, true
	case OpenGauss:
		return Descriptor{kind, "openGauss", "postgres", "server", "postgres", 5432, contract.Capabilities{Objects: true, DesignViews: true, Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Explain: true, Import: true, Keyset: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true}}, true
	case GaussDB:
		return Descriptor{kind, "GaussDB", "postgres", "server", "postgres", 5432, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Explain: true, Import: true, Keyset: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true}}, true
	case Kingbase:
		return Descriptor{kind, "KingbaseES", "postgres", "server", "postgres", 54321, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Explain: true, Import: true, Keyset: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true}}, true
	case PostgreSQL:
		return Descriptor{kind, "PostgreSQL", "postgres", "server", "postgres", 5432, contract.Capabilities{Objects: true, DesignViews: true, Backup: true, Restore: true, Import: true, Maintenance: true, Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Explain: true, DesignTables: true, Keyset: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true}}, true
	case Cloudberry:
		// Native distribution and storage must be preserved before offering
		// schema mutation, import or PostgreSQL administration tools.
		return Descriptor{kind, "Apache Cloudberry", "postgres", "server", "postgres", 5432, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Explain: true, Keyset: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true}}, true
	case OpenTenBase:
		return Descriptor{kind, "OpenTenBase", "postgres", "server", "postgres", 11000, contract.Capabilities{Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Explain: true, Keyset: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true}}, true
	case SQLite:
		return Descriptor{kind, "SQLite", "sqlite", "file", "sqlite", 0, contract.Capabilities{Backup: true, Restore: true, Import: true, Maintenance: true, DesignTables: true, DesignViews: true, Objects: true, Query: true, Metadata: true, Schemas: true, Transactions: true, EditableTables: true, Explain: true, Keyset: true, Count: true, FieldChunks: true, Analysis: true, Export: true, JSONL: true}}, true
	case ClickHouse:
		return Descriptor{kind, "ClickHouse", "clickhouse", "server", "clickhouse", 9000, contract.Capabilities{Query: true, Metadata: true, Explain: true, Count: true, Export: true, JSONL: true}}, true
	case MQTT:
		return Descriptor{kind, "MQTT", "mqtt", "server", "", 1883, contract.Capabilities{}}, true
	case RabbitMQ:
		return Descriptor{kind, "RabbitMQ", "rabbitmq", "server", "", 5672, contract.Capabilities{Metadata: true, Objects: true, Documents: true, Export: true}}, true
	case Kafka:
		return Descriptor{kind, "Apache Kafka", "kafka", "server", "", 9092, contract.Capabilities{Metadata: true, Objects: true, Documents: true, Export: true}}, true
	case RocketMQ:
		return Descriptor{kind, "Apache RocketMQ", "rocketmq", "server", "", 9876, contract.Capabilities{Metadata: true, Objects: true, Documents: true, Export: true}}, true
	case Pulsar:
		return Descriptor{kind, "Apache Pulsar", "pulsar", "server", "", 6650, contract.Capabilities{Metadata: true, Objects: true, Documents: true, Export: true}}, true
	case Nacos:
		return Descriptor{kind, "Nacos", "nacos", "server", "", 8848, contract.Capabilities{}}, true
	}
	return Descriptor{}, false
}

// FieldTypes offers common candidates without restricting custom declarations.
func (d Descriptor) FieldTypes() []string {
	switch d.Kind {
	case TDengine:
		return []string{"TIMESTAMP", "BOOL", "TINYINT", "SMALLINT", "INT", "BIGINT", "TINYINT UNSIGNED", "SMALLINT UNSIGNED", "INT UNSIGNED", "BIGINT UNSIGNED", "FLOAT", "DOUBLE", "VARCHAR(255)", "NCHAR(255)", "VARBINARY(255)", "JSON", "GEOMETRY", "DECIMAL(38,10)"}
	case IoTDB:
		return []string{"BOOLEAN", "INT32", "INT64", "FLOAT", "DOUBLE", "TEXT", "TIMESTAMP", "DATE", "BLOB", "STRING"}
	case QuestDB:
		return []string{"BYTE", "SHORT", "INT", "LONG", "FLOAT", "DOUBLE", "STRING", "SYMBOL", "CHAR", "BOOLEAN", "DATE", "TIMESTAMP", "BINARY", "UUID", "LONG256", "IPv4", "GEOHASH(8c)"}
	case Dameng:
		return []string{"BIGINT", "INT", "DECIMAL(38,20)", "VARCHAR(255)", "CLOB", "BLOB", "VARBINARY(255)", "BIT", "DATE", "TIME(6)", "TIMESTAMP(6)", "TIMESTAMP(6) WITH TIME ZONE"}
	case Oracle:
		return []string{"NUMBER(19,0)", "NUMBER(38,20)", "VARCHAR2(255)", "NVARCHAR2(255)", "DATE", "TIMESTAMP(9)", "TIMESTAMP WITH TIME ZONE", "CLOB", "NCLOB", "BLOB", "RAW(16)"}
	case DuckDB:
		return []string{"BIGINT", "HUGEINT", "DECIMAL(18,2)", "VARCHAR", "BOOLEAN", "DATE", "TIMESTAMP", "TIMESTAMPTZ", "BLOB", "UUID", "JSON", "INTEGER[]"}
	case SQLServer:
		return []string{"bigint", "int", "smallint", "decimal(18,2)", "nvarchar(255)", "nvarchar(max)", "datetime2", "datetimeoffset", "date", "varbinary(max)", "bit", "uniqueidentifier"}
	case MySQL, MariaDB, TiDB, OceanBase, TDSQL, PolarDB, GreatSQL, Dolt:
		return []string{"bigint", "int", "smallint", "decimal(10,2)", "varchar(255)", "text", "datetime", "timestamp", "date", "json", "blob", "boolean"}
	case PostgreSQL, Cloudberry, OpenTenBase, CockroachDB, KWDB, OpenGauss, GaussDB, Kingbase:
		return []string{"bigint", "integer", "smallint", "numeric(10,2)", "text", "varchar(255)", "boolean", "timestamp", "timestamptz", "date", "json", "jsonb", "bytea", "uuid"}
	case SQLite, RQLite:
		return []string{"INTEGER", "TEXT", "REAL", "BLOB", "NUMERIC"}
	}
	return nil
}
