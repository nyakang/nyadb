package connections

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// NormalizeProfile validates public settings and applies their canonical values.
// Variants are normalized in place; callers retaining them must clone the slice.
func NormalizeProfile(p Profile) (Profile, error) {
	if p.Kind != Access && p.AccessOptions != (AccessOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != DB2 && p.DB2Options != (DB2Options{}) {
		return p, ErrInvalid
	}
	if !p.Kind.IsSchemaAgent() && p.SchemaAgentOptions != (SchemaAgentOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != Kylin && p.KylinOptions != (KylinOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != Phoenix && p.PhoenixOptions != (PhoenixOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != Dremio && p.DremioOptions != (DremioOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != IRIS && p.IRISOptions != (IRISOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != Firebird && p.FirebirdOptions != (FirebirdOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != ManticoreSearch && p.ManticoreOptions != (ManticoreOptions{}) {
		return p, fmt.Errorf("%w: Manticore options on another engine", ErrInvalid)
	}
	if p.Kind != PrestoSQL && p.PrestoSQLOptions != (PrestoSQLOptions{}) {
		return p, fmt.Errorf("%w: PrestoSQL options on another engine", ErrInvalid)
	}
	if p.Kind != Databend && p.DatabendOptions != (DatabendOptions{}) {
		return p, fmt.Errorf("%w: Databend options on another engine", ErrInvalid)
	}
	if p.Kind != ZooKeeper && p.ZooKeeperOptions != (ZooKeeperOptions{}) {
		return p, fmt.Errorf("%w: ZooKeeper options on another engine", ErrInvalid)
	}
	if p.Kind != TDengine && p.TDengineOptions != (TDengineOptions{}) {
		return p, fmt.Errorf("%w: TDengine options on another engine", ErrInvalid)
	}
	if p.Kind != HBase && p.HBaseOptions != (HBaseOptions{}) {
		return p, fmt.Errorf("%w: HBase options on another engine", ErrInvalid)
	}
	if p.Kind != ClickHouse && p.ClickHouseOptions != (ClickHouseOptions{}) {
		return p, fmt.Errorf("%w: ClickHouse options on another engine", ErrInvalid)
	}
	if p.Kind != IoTDB && hasIoTDBOptions(p.IoTDBOptions) {
		return p, fmt.Errorf("%w: IoTDB options on another engine", ErrInvalid)
	}
	if p.Kind != QuestDB && p.QuestDBOptions != (QuestDBOptions{}) {
		return p, fmt.Errorf("%w: QuestDB options on another engine", ErrInvalid)
	}
	if p.Kind != RQLite && p.RQLiteOptions != (RQLiteOptions{}) {
		return p, fmt.Errorf("%w: RQLite options on another engine", ErrInvalid)
	}
	if p.Kind != Turso && p.TursoOptions != (TursoOptions{}) {
		return p, fmt.Errorf("%w: Turso options on another engine", ErrInvalid)
	}
	if p.Kind != H2 && p.H2Options != (H2Options{}) {
		return p, fmt.Errorf("%w: H2 options on another engine", ErrInvalid)
	}
	if p.Kind != SelectDB && p.SelectDBOptions != (SelectDBOptions{}) {
		return p, fmt.Errorf("%w: SelectDB options on another engine", ErrInvalid)
	}
	if p.Kind != Consul && p.ConsulOptions != (ConsulOptions{}) {
		return p, fmt.Errorf("%w: Consul options on another engine", ErrInvalid)
	}
	if p.Kind != Etcd && p.EtcdOptions != (EtcdOptions{}) {
		return p, fmt.Errorf("%w: etcd options on another engine", ErrInvalid)
	}
	if p.Kind != Neo4j && p.Neo4jOptions != (Neo4jOptions{}) {
		return p, fmt.Errorf("%w: Neo4j options on another engine", ErrInvalid)
	}
	if p.Kind != VictoriaMetrics && p.VictoriaMetricsOptions != (VictoriaMetricsOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != InfluxDB && p.InfluxDBOptions != (InfluxDBOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != InfluxDB3 && p.InfluxDB3Options != (InfluxDB3Options{}) {
		return p, ErrInvalid
	}
	if p.Kind != Milvus && p.MilvusOptions != (MilvusOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != Weaviate && p.WeaviateOptions != (WeaviateOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != ChromaDB && p.ChromaOptions != (ChromaOptions{}) {
		return p, ErrInvalid
	}
	if p.Kind != Qdrant && p.QdrantOptions != (QdrantOptions{}) {
		return p, fmt.Errorf("%w: Qdrant options on another engine", ErrInvalid)
	}
	if p.Kind != Meilisearch && p.MeilisearchOptions != (MeilisearchOptions{}) {
		return p, fmt.Errorf("%w: Meilisearch options on another engine", ErrInvalid)
	}
	if p.Kind != CouchDB && p.CouchDBOptions != (CouchDBOptions{}) {
		return p, fmt.Errorf("%w: CouchDB options on another engine", ErrInvalid)
	}
	if p.Kind != Cassandra && p.CassandraOptions != (CassandraOptions{}) {
		return p, fmt.Errorf("%w: Cassandra options on another engine", ErrInvalid)
	}
	if p.Kind != Solr && p.SolrOptions != (SolrOptions{}) {
		return p, fmt.Errorf("%w: Solr options on another engine", ErrInvalid)
	}
	if p.Kind != Easysearch && p.EasysearchOptions != (EasysearchOptions{}) {
		return p, fmt.Errorf("%w: Easysearch options on another engine", ErrInvalid)
	}
	if p.Kind != Elasticsearch && p.ElasticsearchOptions != (ElasticsearchOptions{}) {
		return p, fmt.Errorf("%w: Elasticsearch options on another engine", ErrInvalid)
	}
	if p.Kind != Trino && p.TrinoOptions != (TrinoOptions{}) {
		return p, fmt.Errorf("%w: Trino options on another engine", ErrInvalid)
	}
	if p.Kind != StarRocks && p.StarRocksOptions != (StarRocksOptions{}) {
		return p, fmt.Errorf("%w: StarRocks options on another engine", ErrInvalid)
	}
	if p.Kind != Doris && p.DorisOptions != (DorisOptions{}) {
		return p, fmt.Errorf("%w: Doris options on another engine", ErrInvalid)
	}
	if !ValidProfileColor(p.Color) {
		return p, fmt.Errorf("%w: invalid connection color", ErrInvalid)
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Kind != Dameng && p.DamengOptions != (DamengOptions{}) {
		return p, fmt.Errorf("%w: DM8 options on another engine", ErrInvalid)
	}
	if p.Kind != GaussDB && p.GaussDBOptions != (GaussDBOptions{}) {
		return p, fmt.Errorf("%w: GaussDB options on another engine", ErrInvalid)
	}
	if p.Kind != Redis && p.RedisOptions != (RedisOptions{}) {
		return p, fmt.Errorf("%w: Redis options on another engine", ErrInvalid)
	}
	if p.Kind != MongoDB && p.MongoDBOptions != (MongoDBOptions{}) {
		return p, fmt.Errorf("%w: MongoDB options on another engine", ErrInvalid)
	}
	if p.Kind != Oracle && p.OracleOptions != (OracleOptions{}) {
		return p, fmt.Errorf("%w: Oracle options on another engine", ErrInvalid)
	}
	if p.Kind != DuckDB && p.DuckDBOptions != (DuckDBOptions{}) {
		return p, fmt.Errorf("%w: DuckDB options on another engine", ErrInvalid)
	}
	if p.Kind != SQLServer && p.SQLServerOptions != (SQLServerOptions{}) {
		return p, fmt.Errorf("%w: SQL Server options on another engine", ErrInvalid)
	}
	if p.Kind != DynamoDB && p.DynamoDBOptions != (DynamoDBOptions{}) {
		return p, fmt.Errorf("%w: DynamoDB options on another engine", ErrInvalid)
	}
	if p.Kind != MQTT && !mqttOptionsEmpty(p.MQTTOptions) {
		return p, fmt.Errorf("%w: MQTT options on another engine", ErrInvalid)
	}
	if p.Kind != Nacos && p.NacosOptions != (NacosOptions{}) {
		return p, fmt.Errorf("%w: Nacos options on another engine", ErrInvalid)
	}
	if p.Kind != RabbitMQ && p.RabbitMQOptions != (RabbitMQOptions{}) {
		return p, fmt.Errorf("%w: RabbitMQ options on another engine", ErrInvalid)
	}
	if p.Kind != Kafka && p.KafkaOptions != (KafkaOptions{}) {
		return p, fmt.Errorf("%w: Kafka options on another engine", ErrInvalid)
	}
	if p.Kind != RocketMQ && p.RocketMQOptions != (RocketMQOptions{}) {
		return p, fmt.Errorf("%w: RocketMQ options on another engine", ErrInvalid)
	}
	if p.Kind != Pulsar && p.PulsarOptions != (PulsarOptions{}) {
		return p, fmt.Errorf("%w: Pulsar options on another engine", ErrInvalid)
	}
	p.GroupName = strings.TrimSpace(p.GroupName)
	if p.GroupName != "" {
		if err := ValidateGroupName(p.GroupName); err != nil {
			return p, err
		}
	}
	if !p.Kind.IsPostgreSQLFamily() && p.PostgreSQLOptions != (PostgreSQLOptions{}) {
		return p, fmt.Errorf("%w: PostgreSQL options on another engine", ErrInvalid)
	}
	if p.Kind != SQLite && (p.SQLiteOptions.Version != 0 || p.SQLiteOptions.MaxConnections != 0 || p.SQLiteOptions.SQLMaxConnections != 0 || p.SQLiteOptions.ReadOnly || p.SQLiteOptions.RequireExisting || p.SQLiteOptions.BusyTimeoutMS != 0 || p.SQLiteOptions.ForeignKeys || len(p.SQLiteOptions.Attachments) > 0) {
		return p, fmt.Errorf("%w: SQLite options on another engine", ErrInvalid)
	}
	p.ActiveVariant = strings.TrimSpace(p.ActiveVariant)
	if len(p.Variants) > 16 {
		return p, fmt.Errorf("%w: too many connection configurations", ErrInvalid)
	}
	for i, variant := range p.Variants {
		variant.Name = strings.TrimSpace(variant.Name)
		if variant.Name == "" || utf8.RuneCountInString(variant.Name) > 120 ||
			strings.ContainsRune(variant.Name, 0) {
			return p, fmt.Errorf("%w: invalid configuration name", ErrInvalid)
		}
		for j := 0; j < i; j++ {
			if strings.EqualFold(p.Variants[j].Name, variant.Name) {
				return p, fmt.Errorf("%w: duplicate configuration name", ErrInvalid)
			}
		}
		if !p.Kind.IsMySQLFamily() {
			return p, fmt.Errorf("%w: alternative configurations require MySQL", ErrInvalid)
		}
		checked, err := NormalizeProfile(Profile{Name: "configuration", Kind: p.Kind,
			Host: variant.Host, Port: variant.Port, Database: variant.Database,
			Username: variant.Username, TLSMode: variant.TLSMode,
			MySQLAdvanced: variant.MySQLAdvanced})
		if err != nil {
			return p, fmt.Errorf("%w: configuration %s: %v", ErrInvalid, variant.Name, err)
		}
		// The host is a hostname/IP, never a URL or userinfo-bearing DSN.
		if strings.ContainsAny(checked.Host, "@/?!#") {
			return p, fmt.Errorf("%w: invalid configuration host", ErrInvalid)
		}
		variant.Host, variant.Port, variant.Database = checked.Host, checked.Port, checked.Database
		variant.Username, variant.TLSMode = checked.Username, checked.TLSMode
		variant.MySQLAdvanced = checked.MySQLAdvanced
		p.Variants[i] = variant
	}
	if p.ActiveVariant != "" {
		if !p.Kind.IsMySQLFamily() {
			return p, fmt.Errorf("%w: active alternatives require MySQL", ErrInvalid)
		}
		found := false
		for _, variant := range p.Variants {
			if strings.EqualFold(variant.Name, p.ActiveVariant) {
				p.ActiveVariant, found = variant.Name, true
				break
			}
		}
		if !found {
			return p, fmt.Errorf("%w: active configuration does not exist", ErrInvalid)
		}
	}
	p.Host = strings.TrimSpace(p.Host)
	if p.Kind != Dameng && p.Kind != Kylin && !p.Kind.IsSchemaAgent() {
		if p.Kind != ManticoreSearch && p.Kind != PrestoSQL && p.Kind != Access && p.Kind != IRIS && p.Kind != Dremio && p.Kind != DB2 && p.Kind != Firebird && p.Kind != Databend && p.Kind != H2 && p.Kind != ZooKeeper && p.Kind != Consul && p.Kind != Etcd && p.Kind != Cassandra && p.Kind != Qdrant && p.Kind != ChromaDB && p.Kind != InfluxDB && p.Kind != InfluxDB3 && p.Kind != Weaviate && p.Kind != VictoriaMetrics && p.Kind != Neo4j {
			p.Database = strings.TrimSpace(p.Database)
		}
		if p.Kind != ManticoreSearch && p.Kind != PrestoSQL && p.Kind != Access && p.Kind != IRIS && p.Kind != Dremio && p.Kind != DB2 && p.Kind != Firebird && p.Kind != Databend && p.Kind != RQLite && p.Kind != Turso && p.Kind != H2 && p.Kind != ZooKeeper && p.Kind != Consul && p.Kind != Etcd && p.Kind != Qdrant && p.Kind != ChromaDB && p.Kind != InfluxDB && p.Kind != InfluxDB3 && p.Kind != Weaviate && p.Kind != VictoriaMetrics && p.Kind != Meilisearch && p.Kind != CouchDB && p.Kind != Solr && p.Kind != Cassandra && p.Kind != Neo4j {
			p.Username = strings.TrimSpace(p.Username)
		}
	}
	p.TLSMode = strings.ToLower(strings.TrimSpace(p.TLSMode))
	// Notes are user-authored multiline profile metadata, not credentials.
	if !utf8.ValidString(p.Notes) || strings.ContainsRune(p.Notes, 0) || len(p.Notes) > 64*1024 {
		return p, fmt.Errorf("%w: connection notes must be valid UTF-8, NUL-free, and at most 64 KiB", ErrInvalid)
	}
	if p.Name == "" || utf8.RuneCountInString(p.Name) > 120 || strings.ContainsRune(p.Name, 0) {
		return p, fmt.Errorf("%w: name must contain 1 to 120 characters", ErrInvalid)
	}
	for _, v := range []string{p.Host, p.Database, p.Username, p.TLSMode} {
		if strings.ContainsRune(v, 0) {
			return p, fmt.Errorf("%w: NUL byte in field", ErrInvalid)
		}
	}
	switch p.Kind {
	case Access:
		return normalizeAccessProfile(p)
	case DB2:
		return normalizeDB2Profile(p)
	case Xugu, YashanDB, Oscar, Vastbase, GBase8a, GBase8s, GBase8c, HighGo, UXDB, Cache, Vertica:
		return normalizeSchemaAgent(p)
	case Kylin:
		return normalizeKylinProfile(p)
	case Phoenix:
		return normalizePhoenixProfile(p)
	case Dremio:
		return normalizeDremioProfile(p)
	case IRIS:
		return normalizeIRISProfile(p)
	case Firebird:
		return normalizeFirebirdProfile(p)
	case ManticoreSearch:
		return normalizeManticoreProfile(p)
	case PrestoSQL:
		return normalizePrestoSQLProfile(p)
	case Databend:
		return normalizeDatabendProfile(p)
	case ZooKeeper:
		return normalizeZooKeeperProfile(p)
	case TDengine:
		return normalizeTDengineProfile(p)
	case HBase:
		return normalizeHBaseProfile(p)
	case IoTDB:
		return normalizeIoTDBProfile(p)
	case QuestDB:
		return normalizeQuestDBProfile(p)
	case RQLite:
		return normalizeRQLiteProfile(p)
	case Turso:
		return normalizeTursoProfile(p)
	case H2:
		return normalizeH2Profile(p)
	case Consul:
		return normalizeConsulProfile(p)
	case Etcd:
		return normalizeEtcdProfile(p)
	case Neo4j:
		return normalizeNeo4jProfile(p)
	case VictoriaMetrics:
		return normalizeVictoriaMetricsProfile(p)
	case InfluxDB:
		return normalizeInfluxDBProfile(p)
	case InfluxDB3:
		return normalizeInfluxDB3Profile(p)
	case Milvus:
		return normalizeMilvusProfile(p)
	case Weaviate:
		return normalizeWeaviateProfile(p)
	case ChromaDB:
		return normalizeChromaProfile(p)
	case Qdrant:
		return normalizeQdrantProfile(p)
	case Meilisearch:
		return normalizeMeilisearchProfile(p)
	case CouchDB:
		return normalizeCouchDBProfile(p)
	case Cassandra:
		return normalizeCassandraProfile(p)
	case Solr:
		return normalizeSolrProfile(p)
	case Easysearch:
		return normalizeEasysearchProfile(p)
	case Elasticsearch:
		return normalizeElasticsearchProfile(p)
	case Trino:
		return normalizeTrinoProfile(p)
	case StarRocks:
		return normalizeStarRocksProfile(p)
	case Doris:
		return normalizeDorisProfile(p)
	case SelectDB:
		return normalizeSelectDBProfile(p)
	case Dameng:
		if p.MySQLAdvanced != (MySQLAdvanced{}) {
			return p, fmt.Errorf("%w: MySQL options on DM8", ErrInvalid)
		}
		cfg, err := DamengProfileConfig(p)
		if err != nil {
			return p, err
		}
		p.Host, p.Port, p.TLSMode, p.DamengOptions = cfg.Host, cfg.Port, cfg.TLSMode, cfg.Options
		return p, nil
	case Kingbase:
		if p.MySQLAdvanced != (MySQLAdvanced{}) {
			return p, fmt.Errorf("%w: MySQL options on Kingbase", ErrInvalid)
		}
		cfg, err := KingbaseProfileConfig(p)
		if err != nil {
			return p, err
		}
		p.Host, p.Port, p.TLSMode, p.PostgreSQLOptions = cfg.Host, cfg.Port, cfg.TLSMode, cfg.Options
		return p, nil
	case GaussDB:
		if p.MySQLAdvanced != (MySQLAdvanced{}) {
			return p, fmt.Errorf("%w: MySQL options on GaussDB", ErrInvalid)
		}
		return normalizeGaussDBProfile(p)
	case Redis:
		return normalizeRedisProfile(p)
	case MongoDB:
		return normalizeMongoDBProfile(p)
	case DynamoDB:
		return normalizeDynamoDBProfile(p)
	case DuckDB:
		var err error
		p.DuckDBOptions, err = NormalizeDuckDBOptions(p.DuckDBOptions)
		if err != nil {
			return p, err
		}
		if p.Database == "" || p.Host != "" || p.Port != 0 || p.Username != "" || p.TLSMode != "" || p.MySQLAdvanced != (MySQLAdvanced{}) {
			return p, fmt.Errorf("%w: DuckDB requires a file path or :memory: and no server settings", ErrInvalid)
		}
		if p.Database == ":memory:" && p.DuckDBOptions.ReadOnly {
			return p, fmt.Errorf("%w: an in-memory DuckDB database cannot be read-only", ErrInvalid)
		}
	case MySQL, MariaDB, TiDB, OceanBase, TDSQL, PolarDB, GreatSQL, Dolt, PostgreSQL, Cloudberry, OpenTenBase, CockroachDB, KWDB, OpenGauss, ClickHouse, SQLServer, Oracle, MQTT, RabbitMQ, Kafka, RocketMQ, Pulsar, Nacos, Ignite, Ignite3, Hive, Spark, Kyuubi, Impala, NebulaGraph, Exasol:
		if p.Kind == Oracle {
			var err error
			p.OracleOptions, err = NormalizeOracleOptions(p.OracleOptions)
			if err != nil {
				return p, err
			}
			if p.Database == "" || p.Username == "" || !validEngineText(p.Username, 128) || strings.ContainsAny(p.Host, "@/?!#\\()= \t\r\n") || !validEngineText(p.Database, 4096) || strings.ContainsAny(p.Database, "()=\\ \t\r\n") {
				return p, fmt.Errorf("%w: Oracle requires a hostname, service/SID and username", ErrInvalid)
			}
			if p.OracleOptions.DefaultSchema == "" {
				p.OracleOptions.DefaultSchema = strings.ToUpper(p.Username)
			}
			if p.TLSMode == "" {
				p.TLSMode = "disable"
			}
			if p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" {
				return p, fmt.Errorf("%w: Oracle TLS must be disable, require or verify-full", ErrInvalid)
			}
			if p.TLSMode == "disable" && (p.OracleOptions.CAFile != "" || p.OracleOptions.ServerName != "") {
				return p, fmt.Errorf("%w: Oracle certificate settings require TCPS", ErrInvalid)
			}
		}
		if p.Kind == SQLServer {
			var err error
			p.SQLServerOptions, err = NormalizeSQLServerOptions(p.SQLServerOptions)
			if err != nil {
				return p, err
			}
			if p.Database == "" || p.Username == "" || len([]rune(p.Database)) > 128 || strings.ContainsAny(p.Host, "@/?!#\\ \t\r\n") {
				return p, fmt.Errorf("%w: SQL Server requires a hostname, database and SQL username", ErrInvalid)
			}
			if p.TLSMode == "" {
				p.TLSMode = "verify-full"
			}
			if p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" {
				return p, fmt.Errorf("%w: SQL Server TLS must be disable, require or verify-full", ErrInvalid)
			}
			if p.TLSMode == "disable" && (p.SQLServerOptions.CAFile != "" || p.SQLServerOptions.ServerName != "") {
				return p, fmt.Errorf("%w: SQL Server certificate settings require TLS", ErrInvalid)
			}
		}
		if p.Kind.IsMySQLFamily() {
			var err error
			p.MySQLAdvanced, err = NormalizeMySQLAdvanced(p.MySQLAdvanced)
			if err != nil {
				return p, err
			}
		} else if p.MySQLAdvanced != (MySQLAdvanced{}) {
			return p, fmt.Errorf("%w: MySQL options on another engine", ErrInvalid)
		}
		if p.Kind == CockroachDB {
			if p.Database == "" || p.Username == "" || strings.ContainsAny(p.Host, "@/?!#\\ \t\r\n") {
				return p, fmt.Errorf("%w: CockroachDB requires a hostname, database and username", ErrInvalid)
			}
			if p.TLSMode == "" {
				p.TLSMode = "verify-full"
			}
			if p.PostgreSQLOptions.ToolsDirectory != "" {
				return p, fmt.Errorf("%w: CockroachDB does not use PostgreSQL backup tools", ErrInvalid)
			}
		}
		if p.Kind == KWDB {
			if p.Database == "" || p.Username == "" || strings.ContainsAny(p.Host, "@/?!#\\ \t\r\n") {
				return p, fmt.Errorf("%w: KWDB requires a hostname, database and username", ErrInvalid)
			}
			if p.TLSMode == "" {
				p.TLSMode = "disable"
			}
			if p.PostgreSQLOptions.ToolsDirectory != "" {
				return p, fmt.Errorf("%w: KWDB does not use PostgreSQL backup tools", ErrInvalid)
			}
			if p.PostgreSQLOptions.LockTimeoutMS != 0 {
				return p, fmt.Errorf("%w: KWDB does not support a per-connection lock timeout", ErrInvalid)
			}
		}
		if p.Kind == OpenGauss {
			if p.PostgreSQLOptions.LockTimeoutMS != 0 {
				return p, fmt.Errorf("%w: openGauss per-connection lock timeout is unavailable", ErrInvalid)
			}
			if p.Database == "" || p.Username == "" || strings.ContainsAny(p.Host, "@/?!#\\ \t\r\n") {
				return p, fmt.Errorf("%w: openGauss requires a hostname, database and username", ErrInvalid)
			}
			if p.TLSMode == "" {
				p.TLSMode = "verify-full"
			}
			if p.PostgreSQLOptions.ToolsDirectory != "" {
				return p, fmt.Errorf("%w: openGauss requires its own backup tools", ErrInvalid)
			}
		}
		if p.Kind == Cloudberry || p.Kind == OpenTenBase {
			if p.Database == "" || p.Username == "" || strings.ContainsAny(p.Host, "@/?!#\\ \t\r\n") || p.PostgreSQLOptions.ToolsDirectory != "" {
				return p, fmt.Errorf("%w: %s requires a hostname, database and username; PostgreSQL backup tools are unavailable", ErrInvalid, p.Kind)
			}
		}
		if p.Kind.IsPostgreSQLFamily() {
			var err error
			p.PostgreSQLOptions, err = NormalizePostgreSQLOptions(p.PostgreSQLOptions)
			if err != nil {
				return p, err
			}
		}
		if p.Host == "" || p.Port == 0 {
			return p, fmt.Errorf("%w: server host and port are required", ErrInvalid)
		}
		if p.Kind == ClickHouse {
			if strings.ContainsAny(p.Host, "@/?!#\\") || strings.ContainsAny(p.Host, " \t\r\n") || p.Database == "" || p.Username == "" {
				return p, fmt.Errorf("%w: ClickHouse requires a hostname, database and username", ErrInvalid)
			}
			if p.TLSMode == "" {
				p.TLSMode = "disable"
			}
			if p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" {
				return p, fmt.Errorf("%w: ClickHouse TLS must be disable, require or verify-full", ErrInvalid)
			}
			var clickErr error
			p.ClickHouseOptions, clickErr = NormalizeClickHouseOptions(p.ClickHouseOptions, p.TLSMode)
			if clickErr != nil {
				return p, clickErr
			}
		}
		if p.Kind == MQTT {
			var err error
			p.MQTTOptions, err = NormalizeMQTTOptions(p.MQTTOptions)
			if err != nil {
				return p, err
			}
			if strings.ContainsAny(p.Host, "@/?#\\") || strings.ContainsAny(p.Host, " \t\r\n") {
				return p, fmt.Errorf("%w: MQTT requires a valid hostname", ErrInvalid)
			}
			if p.TLSMode == "" {
				p.TLSMode = "disable"
			}
			if p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" {
				return p, fmt.Errorf("%w: MQTT TLS must be disable, require or verify-full", ErrInvalid)
			}
			if p.TLSMode == "disable" && (p.MQTTOptions.CAFile != "" || p.MQTTOptions.ClientCertFile != "" || p.MQTTOptions.ClientKeyFile != "") {
				return p, fmt.Errorf("%w: MQTT certificate files require TLS", ErrInvalid)
			}
		}
		if p.Kind == Nacos {
			var err error
			p.NacosOptions, err = NormalizeNacosOptions(p.NacosOptions)
			if err != nil {
				return p, err
			}
			if strings.ContainsAny(p.Host, "@/?#\\") || strings.ContainsAny(p.Host, " \t\r\n") || p.Username != "" && !validEngineText(p.Username, 128) {
				return p, fmt.Errorf("%w: Nacos requires a valid hostname and username", ErrInvalid)
			}
		}
		if p.Kind == RabbitMQ {
			var err error
			p.RabbitMQOptions, err = NormalizeRabbitMQOptions(p.RabbitMQOptions)
			if err != nil {
				return p, err
			}
			if strings.ContainsAny(p.Host, "@/?#\\") || strings.ContainsAny(p.Host, " \t\r\n") || p.Username == "" {
				return p, fmt.Errorf("%w: RabbitMQ requires a valid hostname and username", ErrInvalid)
			}
			if p.TLSMode == "" {
				p.TLSMode = "disable"
			}
			if p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" {
				return p, fmt.Errorf("%w: RabbitMQ TLS must be disable, require or verify-full", ErrInvalid)
			}
			if p.TLSMode == "disable" && (p.RabbitMQOptions.CAFile != "" || p.RabbitMQOptions.ClientCertFile != "" || p.RabbitMQOptions.ClientKeyFile != "" || p.RabbitMQOptions.ServerName != "" || p.RabbitMQOptions.InsecureSkipVerify) {
				return p, fmt.Errorf("%w: RabbitMQ TLS options require TLS", ErrInvalid)
			}
			if p.TLSMode == "verify-full" && p.RabbitMQOptions.InsecureSkipVerify {
				return p, fmt.Errorf("%w: RabbitMQ verify-full cannot skip certificate verification", ErrInvalid)
			}
		}
		if p.Kind == Kafka {
			var err error
			p.KafkaOptions, err = NormalizeKafkaOptions(p.KafkaOptions)
			if err != nil {
				return p, err
			}
			if p.TLSMode == "" {
				p.TLSMode = "disable"
			}
			if p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" {
				return p, fmt.Errorf("%w: Kafka TLS must be disable, require or verify-full", ErrInvalid)
			}
			if p.TLSMode == "disable" && (p.KafkaOptions.CAFile != "" || p.KafkaOptions.ClientCertFile != "" || p.KafkaOptions.ClientKeyFile != "" || p.KafkaOptions.ServerName != "" || p.KafkaOptions.InsecureSkipVerify) {
				return p, fmt.Errorf("%w: Kafka TLS options require TLS", ErrInvalid)
			}
			if p.TLSMode == "verify-full" && p.KafkaOptions.InsecureSkipVerify {
				return p, fmt.Errorf("%w: Kafka verify-full cannot skip certificate verification", ErrInvalid)
			}
			if strings.ContainsAny(p.Host, "@/?#\\") || strings.ContainsAny(p.Host, " \t\r\n") {
				return p, fmt.Errorf("%w: Kafka requires a valid hostname", ErrInvalid)
			}
		}
		if p.Kind == RocketMQ {
			var err error
			p.RocketMQOptions, err = NormalizeRocketMQOptions(p.RocketMQOptions)
			if err != nil {
				return p, err
			}
			if strings.ContainsAny(p.Host, "@/?#\\") || strings.ContainsAny(p.Host, " \t\r\n") {
				return p, fmt.Errorf("%w: RocketMQ requires a valid hostname", ErrInvalid)
			}
			if p.Port == 0 {
				p.Port = p.RocketMQOptions.NameServerPort
			}
		}
		if p.Kind == Pulsar {
			var err error
			p.PulsarOptions, err = NormalizePulsarOptions(p.PulsarOptions)
			if err != nil {
				return p, err
			}
			if strings.ContainsAny(p.Host, "@/?#\\") || strings.ContainsAny(p.Host, " \t\r\n") {
				return p, fmt.Errorf("%w: Pulsar requires a valid hostname", ErrInvalid)
			}
			if p.Port == 0 {
				p.Port = 6650
			}
			if p.TLSMode == "" {
				p.TLSMode = "disable"
			}
			if p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" {
				return p, fmt.Errorf("%w: Pulsar TLS must be disable, require or verify-full", ErrInvalid)
			}
			if p.TLSMode == "disable" && (p.PulsarOptions.CAFile != "" || p.PulsarOptions.ClientCertFile != "" || p.PulsarOptions.ClientKeyFile != "" || p.PulsarOptions.ServerName != "" || p.PulsarOptions.InsecureSkipVerify) {
				return p, fmt.Errorf("%w: Pulsar TLS options require TLS", ErrInvalid)
			}
			if p.TLSMode == "verify-full" && p.PulsarOptions.InsecureSkipVerify {
				return p, fmt.Errorf("%w: Pulsar verify-full cannot skip certificate verification", ErrInvalid)
			}
		}
		if p.Kind.IsIgnite() {
			if strings.ContainsAny(p.Host, "@/?#\\") || strings.ContainsAny(p.Host, " \t\r\n") || p.Database == "" || !validEngineText(p.Database, 128) {
				return p, fmt.Errorf("%w: Ignite requires a valid hostname and cache name", ErrInvalid)
			}
			if p.TLSMode == "" {
				p.TLSMode = "disable"
			}
			if p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" {
				return p, fmt.Errorf("%w: Ignite TLS must be disable, require or verify-full", ErrInvalid)
			}
		}
		if (p.Kind == Kyuubi || p.Kind == Impala) && !thriftDatabase.MatchString(p.Database) {
			return p, ErrInvalid
		}
		if p.Kind.IsHiveServer2() {
			if strings.ContainsAny(p.Host, "@/?#\\") || strings.ContainsAny(p.Host, " \t\r\n") || p.Database == "" || !validEngineText(p.Database, 128) {
				return p, fmt.Errorf("%w: %s requires a valid hostname and database", ErrInvalid, p.Kind)
			}
			if p.TLSMode == "" {
				p.TLSMode = "disable"
			}
			if p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" {
				return p, fmt.Errorf("%w: %s TLS must be disable, require or verify-full", ErrInvalid, p.Kind)
			}
		}
		if p.Kind == NebulaGraph {
			if strings.ContainsAny(p.Host, "@/?#\\") || strings.ContainsAny(p.Host, " \t\r\n") || p.Database == "" || p.Username == "" || !validEngineText(p.Database, 128) {
				return p, fmt.Errorf("%w: NebulaGraph requires a valid graphd hostname and space", ErrInvalid)
			}
			if p.TLSMode == "" {
				p.TLSMode = "disable"
			}
			if p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" {
				return p, fmt.Errorf("%w: NebulaGraph TLS must be disable, require or verify-full", ErrInvalid)
			}
		}
		if p.Kind == Exasol {
			if strings.ContainsAny(p.Host, "@/?#\\") || strings.ContainsAny(p.Host, " \t\r\n") || p.Database == "" || p.Username == "" || !validEngineText(p.Database, 128) {
				return p, fmt.Errorf("%w: Exasol requires a valid hostname, database and username", ErrInvalid)
			}
			if p.TLSMode == "" {
				p.TLSMode = "require"
			}
			if p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" {
				return p, fmt.Errorf("%w: Exasol TLS must be disable, require or verify-full", ErrInvalid)
			}
		}
		switch p.TLSMode {
		case "", "disable", "prefer", "require", "verify-ca", "verify-full":
		default:
			return p, fmt.Errorf("%w: unsupported TLS mode", ErrInvalid)
		}
	case SQLite:
		var sqliteErr error
		p.SQLiteOptions, sqliteErr = NormalizeSQLiteOptions(p.SQLiteOptions)
		if sqliteErr != nil {
			return p, sqliteErr
		}
		if p.MySQLAdvanced != (MySQLAdvanced{}) {
			return p, fmt.Errorf("%w: MySQL options on SQLite profile", ErrInvalid)
		}
		if p.Database == "" || p.Host != "" || p.Port != 0 || p.Username != "" || p.TLSMode != "" {
			return p, fmt.Errorf("%w: SQLite requires a file path and no server settings", ErrInvalid)
		}
	default:
		return p, fmt.Errorf("%w: unsupported database kind", ErrInvalid)
	}
	return p, nil
}

func hasIoTDBOptions(o IoTDBOptions) bool {
	return o.Version != 0 || o.Dialect != "" || o.ConnectTimeoutSeconds != 0 || o.QueryTimeoutSeconds != 0 || o.FetchSize != 0 || o.MaxConnections != 0 || o.SQLMaxConnections != 0 || o.TimeZone != "" || o.ConnectRetryMax != 0 || len(o.NodeURLs) > 0 || o.EnableCompression || o.ReadOnly || o.CAFile != "" || o.ClientCertFile != "" || o.ClientKeyFile != "" || o.ServerName != "" || o.InsecureSkipVerify
}
