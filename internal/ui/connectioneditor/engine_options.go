package connectioneditor

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

// EngineFile identifies a public file path. The editor owns the request token;
// the native window supplies only a main-thread completion.
type EngineFile int

const (
	SQLiteAttachedFile EngineFile = iota
	PostgreSQLCAFile
	PostgreSQLCertificateFile
	PostgreSQLKeyFile
	SQLiteMainFile
	DuckDBMainFile
	DuckDBLibraryFile
	DamengLibraryFile
	DamengCAFile
	DamengCertificateFile
	DamengKeyFile
	Neo4jCAFile
	Neo4jCertificateFile
	Neo4jKeyFile
	EtcdCAFile
	EtcdCertificateFile
	EtcdKeyFile
	ConsulCAFile
	ConsulCertificateFile
	ConsulKeyFile
	H2MainFile
	H2NewFile
	H2DriverPackageFile
	H2TLSCAFile
	H2CustomJARFile
	RQLiteCAFile
	RQLiteCertificateFile
	RQLiteKeyFile
	TrinoDriverPackageFile
	TrinoCAFile
	ZooKeeperDriverPackageFile
	ZooKeeperCAFile
	ZooKeeperCertificateFile
	ZooKeeperKeyFile
	DatabendDriverPackageFile
	DatabendCAFile
	DatabendCertificateFile
	DatabendKeyFile
	PrestoSQLDriverPackageFile
	PrestoSQLTrustStoreFile
	PrestoSQLKeyStoreFile
	FirebirdDriverPackageFile
	IoTDBCAFile
	IoTDBCertificateFile
	IoTDBKeyFile
	ClickHouseCAFile
	ClickHouseCertificateFile
	ClickHouseKeyFile
	RabbitMQCAFile
	RabbitMQCertificateFile
	RabbitMQKeyFile
	KafkaCAFile
	KafkaCertificateFile
	KafkaKeyFile
	PulsarCAFile
	PulsarCertificateFile
	PulsarKeyFile
	MQTTCAFile
	MQTTCertificateFile
	MQTTKeyFile
	MeilisearchCAFile
	MeilisearchCertificateFile
	MeilisearchKeyFile
	QdrantCAFile
	QdrantCertificateFile
	QdrantKeyFile
	WeaviateCAFile
	WeaviateCertificateFile
	WeaviateKeyFile
	MilvusCAFile
	MilvusCertificateFile
	MilvusKeyFile
	ChromaCAFile
	ChromaCertificateFile
	ChromaKeyFile
	StarRocksCAFile
	DorisCAFile
	SelectDBCAFile
	HBaseCAFile
	HBaseCertificateFile
	HBaseKeyFile
	TDengineCAFile
	ElasticsearchCAFile
	EasysearchCAFile
	SolrCAFile
	CouchDBCAFile
	InfluxDBCAFile
	InfluxDB3CAFile
	VictoriaMetricsCAFile
	CassandraCAFile
	SQLServerCAFile
	MongoDBCAFile
	RedisCAFile
	RedisSentinelCAFile
	QuestDBCAFile
	OracleCAFile
	DynamoDBCAFile
	DB2DriverPackageFile
	PhoenixDriverPackageFile
	DremioDriverPackageFile
	IRISDriverPackageFile
	AccessMainFile
	AccessDriverPackageFile
	KylinDriverPackageFile
	SchemaAgentDriverPackageFile
	VastbaseCAFile
	VastbaseCertificateFile
	VastbaseKeyFile
	HighGoCAFile
	GBase8cCAFile
	DB2ServerCertificateFile
)

func (s *State) SetEngineFilePicker(pick func(EngineFile, int, uint64)) { s.engineFilePicker = pick }

func (s *State) EngineFileVersion() uint64 { return s.engineFileVersion }

func (s *State) SelectEngineFile(kind EngineFile, row int, version uint64, path string) {
	if !s.active || version != s.engineFileVersion || path == "" {
		return
	}
	if kind == AccessMainFile {
		if s.connectionDraft.Kind == connections.Access {
			s.cancelMySQLConnectionTest()
			s.connectionDraft.Database = path
		}
		return
	}
	if kind == AccessDriverPackageFile {
		if s.connectionDraft.Kind == connections.Access {
			s.ImportDriverPackage(path)
		}
		return
	}
	if kind == DB2DriverPackageFile {
		if s.connectionDraft.Kind == connections.DB2 {
			s.ImportDriverPackage(path)
		}
		return
	}
	if kind == PhoenixDriverPackageFile {
		if s.connectionDraft.Kind == connections.Phoenix {
			s.ImportDriverPackage(path)
		}
		return
	}
	if kind == DremioDriverPackageFile {
		if s.connectionDraft.Kind == connections.Dremio {
			s.ImportDriverPackage(path)
		}
		return
	}
	if kind == SchemaAgentDriverPackageFile {
		if s.connectionDraft.Kind.IsSchemaAgent() {
			s.ImportDriverPackage(path)
		}
		return
	}
	if kind == KylinDriverPackageFile {
		if s.connectionDraft.Kind == connections.Kylin {
			s.ImportDriverPackage(path)
		}
		return
	}
	if kind == IRISDriverPackageFile {
		if s.connectionDraft.Kind == connections.IRIS {
			s.ImportDriverPackage(path)
		}
		return
	}
	if kind == FirebirdDriverPackageFile {
		if s.connectionDraft.Kind == connections.Firebird {
			s.ImportDriverPackage(path)
		}
		return
	}
	if kind >= PrestoSQLDriverPackageFile && kind <= PrestoSQLKeyStoreFile {
		if s.connectionDraft.Kind != connections.PrestoSQL {
			return
		}
		if kind == PrestoSQLDriverPackageFile {
			s.ImportDriverPackage(path)
			return
		}
		if s.connectionDraft.TLSMode == "disable" {
			return
		}
		s.cancelMySQLConnectionTest()
		if kind == PrestoSQLTrustStoreFile {
			s.connectionDraft.PrestoSQLOptions.TrustStorePath = path
		} else {
			s.connectionDraft.PrestoSQLOptions.KeyStorePath = path
		}
		return
	}
	if kind >= DatabendDriverPackageFile && kind <= DatabendKeyFile {
		if s.connectionDraft.Kind != connections.Databend {
			return
		}
		if kind == DatabendDriverPackageFile {
			s.ImportDriverPackage(path)
			return
		}
		if s.connectionDraft.TLSMode != "verify-full" {
			return
		}
		s.cancelMySQLConnectionTest()
		switch kind {
		case DatabendCAFile:
			s.connectionDraft.DatabendOptions.CAFile = path
		case DatabendCertificateFile:
			s.connectionDraft.DatabendOptions.ClientCertFile = path
		case DatabendKeyFile:
			s.connectionDraft.DatabendOptions.ClientKeyFile = path
		}
		return
	}
	if kind >= ZooKeeperDriverPackageFile && kind <= ZooKeeperKeyFile {
		if s.connectionDraft.Kind != connections.ZooKeeper {
			return
		}
		if kind == ZooKeeperDriverPackageFile {
			s.ImportDriverPackage(path)
			return
		}
		if s.connectionDraft.TLSMode != "verify-full" {
			return
		}
		s.cancelMySQLConnectionTest()
		switch kind {
		case ZooKeeperCAFile:
			s.connectionDraft.ZooKeeperOptions.CAFile = path
		case ZooKeeperCertificateFile:
			s.connectionDraft.ZooKeeperOptions.ClientCertFile = path
		case ZooKeeperKeyFile:
			s.connectionDraft.ZooKeeperOptions.ClientKeyFile = path
		}
		return
	}
	if kind >= IoTDBCAFile && kind <= IoTDBKeyFile {
		if s.connectionDraft.Kind != connections.IoTDB || s.connectionDraft.TLSMode == "disable" {
			return
		}
		s.cancelMySQLConnectionTest()
		switch kind {
		case IoTDBCAFile:
			s.connectionDraft.IoTDBOptions.CAFile = path
		case IoTDBCertificateFile:
			s.connectionDraft.IoTDBOptions.ClientCertFile = path
		case IoTDBKeyFile:
			s.connectionDraft.IoTDBOptions.ClientKeyFile = path
		}
		s.connectionError = ""
		return
	}
	if kind >= ClickHouseCAFile && kind <= ClickHouseKeyFile {
		if s.connectionDraft.Kind != connections.ClickHouse || s.connectionDraft.TLSMode == "disable" {
			return
		}
		s.cancelMySQLConnectionTest()
		switch kind {
		case ClickHouseCAFile:
			s.connectionDraft.ClickHouseOptions.CAFile = path
		case ClickHouseCertificateFile:
			s.connectionDraft.ClickHouseOptions.ClientCertFile = path
		case ClickHouseKeyFile:
			s.connectionDraft.ClickHouseOptions.ClientKeyFile = path
		}
		s.connectionError = ""
		return
	}
	if kind >= RabbitMQCAFile && kind <= RabbitMQKeyFile {
		if s.connectionDraft.Kind != connections.RabbitMQ || s.connectionDraft.TLSMode == "disable" {
			return
		}
		s.cancelMySQLConnectionTest()
		switch kind {
		case RabbitMQCAFile:
			s.connectionDraft.RabbitMQOptions.CAFile = path
		case RabbitMQCertificateFile:
			s.connectionDraft.RabbitMQOptions.ClientCertFile = path
		case RabbitMQKeyFile:
			s.connectionDraft.RabbitMQOptions.ClientKeyFile = path
		}
		s.connectionError = ""
		return
	}
	if kind >= KafkaCAFile && kind <= KafkaKeyFile {
		if s.connectionDraft.Kind != connections.Kafka || s.connectionDraft.TLSMode == "disable" {
			return
		}
		s.cancelMySQLConnectionTest()
		switch kind {
		case KafkaCAFile:
			s.connectionDraft.KafkaOptions.CAFile = path
		case KafkaCertificateFile:
			s.connectionDraft.KafkaOptions.ClientCertFile = path
		case KafkaKeyFile:
			s.connectionDraft.KafkaOptions.ClientKeyFile = path
		}
		s.connectionError = ""
		return
	}
	if kind >= PulsarCAFile && kind <= PulsarKeyFile {
		if s.connectionDraft.Kind != connections.Pulsar || s.connectionDraft.TLSMode == "disable" {
			return
		}
		s.cancelMySQLConnectionTest()
		switch kind {
		case PulsarCAFile:
			s.connectionDraft.PulsarOptions.CAFile = path
		case PulsarCertificateFile:
			s.connectionDraft.PulsarOptions.ClientCertFile = path
		case PulsarKeyFile:
			s.connectionDraft.PulsarOptions.ClientKeyFile = path
		}
		s.connectionError = ""
		return
	}
	if kind >= MQTTCAFile && kind <= MQTTKeyFile {
		if s.connectionDraft.Kind != connections.MQTT || s.connectionDraft.TLSMode == "disable" {
			return
		}
		s.cancelMySQLConnectionTest()
		switch kind {
		case MQTTCAFile:
			s.connectionDraft.MQTTOptions.CAFile = path
		case MQTTCertificateFile:
			s.connectionDraft.MQTTOptions.ClientCertFile = path
		case MQTTKeyFile:
			s.connectionDraft.MQTTOptions.ClientKeyFile = path
		}
		s.connectionError = ""
		return
	}
	if s.selectRESTTLSFile(kind, path) {
		return
	}
	if s.selectAnalyticalCAFile(kind, path) {
		return
	}
	if s.selectHBaseTDengineTLSFile(kind, path) {
		return
	}
	if s.selectCAOnlyTLSFile(kind, path) {
		return
	}
	if kind == TrinoDriverPackageFile || kind == TrinoCAFile {
		if s.connectionDraft.Kind != connections.Trino {
			return
		}
		if kind == TrinoDriverPackageFile && s.connectionDraft.TrinoOptions.Mode == "jdbc" {
			s.ImportDriverPackage(path)
		} else if kind == TrinoCAFile && s.connectionDraft.TLSMode == "verify-full" {
			s.cancelMySQLConnectionTest()
			s.connectionDraft.TrinoOptions.CAFile = path
		}
		return
	}
	if kind >= RQLiteCAFile && kind <= RQLiteKeyFile {
		if s.connectionDraft.Kind != connections.RQLite || s.connectionDraft.TLSMode == "disable" || kind == RQLiteCAFile && s.connectionDraft.TLSMode != "verify-full" {
			return
		}
		o := &s.connectionDraft.RQLiteOptions
		switch kind {
		case RQLiteCAFile:
			o.CAFile = path
		case RQLiteCertificateFile:
			o.ClientCertFile = path
		case RQLiteKeyFile:
			o.ClientKeyFile = path
		}
		s.cancelMySQLConnectionTest()
		s.connectionError = ""
		return
	}
	if kind == H2MainFile || kind == H2NewFile || kind == H2DriverPackageFile || kind == H2TLSCAFile || kind == H2CustomJARFile {
		if s.connectionDraft.Kind != connections.H2 {
			return
		}
		if kind == H2CustomJARFile {
			if s.connectionDraft.H2Options.DriverProfile == "h2-custom" {
				if row == -1 {
					s.h2CustomPaths = append(s.h2CustomPaths, path)
				} else if row >= 0 && row < len(s.h2CustomPaths) {
					s.h2CustomPaths[row] = path
				}
				s.engineFileVersion++
			}
		} else if kind == H2DriverPackageFile {
			s.ImportDriverPackage(path)
		} else if kind == H2TLSCAFile && s.connectionDraft.H2Options.Mode == "ssl" {
			s.cancelMySQLConnectionTest()
			s.connectionDraft.H2Options.TLSCAFile = path
		} else if s.connectionDraft.H2Options.Mode == "file" && (kind == H2MainFile) == s.connectionDraft.H2Options.RequireExisting {
			path = h2FileBasePath(path)
			if s.connectionDraft.Database != path {
				s.cancelMySQLConnectionTest()
				s.connectionDraft.Database = path
			}
		}
		return
	}
	if kind >= ConsulCAFile && kind <= ConsulKeyFile {
		if s.connectionDraft.Kind != connections.Consul || s.connectionDraft.TLSMode != "verify-full" {
			return
		}
		o := &s.connectionDraft.ConsulOptions
		switch kind {
		case ConsulCAFile:
			o.CAFile = path
		case ConsulCertificateFile:
			o.ClientCertFile = path
		case ConsulKeyFile:
			o.ClientKeyFile = path
		}
		s.cancelMySQLConnectionTest()
		s.connectionError = ""
		return
	}
	if kind >= EtcdCAFile && kind <= EtcdKeyFile {
		if s.connectionDraft.Kind != connections.Etcd || s.connectionDraft.TLSMode != "verify-full" {
			return
		}
		o := &s.connectionDraft.EtcdOptions
		switch kind {
		case EtcdCAFile:
			o.CAFile = path
		case EtcdCertificateFile:
			if o.Auth == "none" {
				return
			}
			o.ClientCertFile = path
		case EtcdKeyFile:
			if o.Auth == "none" {
				return
			}
			o.ClientKeyFile = path
		}
		s.cancelMySQLConnectionTest()
		s.connectionError = ""
		return
	}
	if kind >= Neo4jCAFile && kind <= Neo4jKeyFile {
		if s.connectionDraft.Kind != connections.Neo4j {
			return
		}
		o := &s.connectionDraft.Neo4jOptions
		switch kind {
		case Neo4jCAFile:
			o.CAFile = path
		case Neo4jCertificateFile:
			o.ClientCertFile = path
		case Neo4jKeyFile:
			o.ClientKeyFile = path
		}
		s.cancelMySQLConnectionTest()
		s.connectionError = ""
		return
	}
	if kind >= DamengLibraryFile && kind <= DamengKeyFile {
		if s.connectionDraft.Kind != connections.Dameng {
			return
		}
		a := &s.connectionDraft.DamengOptions
		switch kind {
		case DamengLibraryFile:
			a.LibraryFile = path
		case DamengCAFile:
			a.CAFile = path
		case DamengCertificateFile:
			a.CertificateFile = path
		case DamengKeyFile:
			a.KeyFile = path
		}
		s.connectionError = ""
		return
	}
	if kind == DuckDBMainFile || kind == DuckDBLibraryFile {
		if s.connectionDraft.Kind != connections.DuckDB {
			return
		}
		if kind == DuckDBMainFile {
			s.connectionDraft.Database = path
		} else {
			s.connectionDraft.DuckDBOptions.LibraryFile = path
		}
		s.connectionError = ""
		return
	}
	if kind == SQLiteMainFile {
		if s.connectionDraft.Kind != connections.SQLite {
			return
		}
		s.connectionDraft.Database = path
	} else if kind == SQLiteAttachedFile {
		if s.connectionDraft.Kind != connections.SQLite || row < 0 || row >= len(s.connectionDraft.SQLiteOptions.Attachments) {
			return
		}
		s.connectionDraft.SQLiteOptions.Attachments[row].File = path
	} else {
		if !s.connectionDraft.Kind.IsPostgreSQLFamily() {
			return
		}
		a := &s.connectionDraft.PostgreSQLOptions
		switch kind {
		case PostgreSQLCAFile:
			a.CAFile = path
		case PostgreSQLCertificateFile:
			a.CertificateFile = path
		case PostgreSQLKeyFile:
			a.KeyFile = path
		default:
			return
		}
	}
	s.connectionError = ""
}

func (s *State) EngineFilePickerError(version uint64) {
	if s.active && version == s.engineFileVersion {
		s.connectionError = locales.Text("无法选择文件，请手动输入文件路径。")
	}
}

func (s *State) initEngineOptionsInputs() {
	if s.connectionDraft.Kind == connections.Access {
		a := s.connectionDraft.AccessOptions
		s.accessDriverChoice = a.DriverVersion
		s.accessNumbers = [2]string{strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.QueryTimeoutSeconds)}
		return
	}
	if s.connectionDraft.Kind == connections.DB2 {
		a := s.connectionDraft.DB2Options
		s.db2DriverChoice = a.DriverVersion
		s.db2Numbers = [2]string{strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.QueryTimeoutSeconds)}
		return
	}
	if s.connectionDraft.Kind == connections.Phoenix {
		a := s.connectionDraft.PhoenixOptions
		s.phoenixDriverChoice = a.DriverVersion
		s.phoenixNumbers = [2]string{strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.QueryTimeoutSeconds)}
		return
	}
	if s.connectionDraft.Kind == connections.Dremio {
		a := s.connectionDraft.DremioOptions
		s.dremioDriverChoice = a.DriverVersion
		s.dremioNumbers = [2]string{strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.QueryTimeoutSeconds)}
		return
	}
	if s.connectionDraft.Kind.IsSchemaAgent() {
		a := s.connectionDraft.SchemaAgentOptions
		s.schemaAgentDriverChoice = a.DriverVersion
		s.schemaAgentNumbers = [2]string{strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.QueryTimeoutSeconds)}
		return
	}
	if s.connectionDraft.Kind == connections.Kylin {
		a := s.connectionDraft.KylinOptions
		s.kylinDriverChoice = a.DriverVersion
		s.kylinNumbers = [2]string{strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.QueryTimeoutSeconds)}
		return
	}
	if s.connectionDraft.Kind == connections.IRIS {
		a := s.connectionDraft.IRISOptions
		s.irisDriverChoice = a.DriverVersion
		s.irisNumbers = [2]string{strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.QueryTimeoutSeconds)}
		return
	}
	if s.connectionDraft.Kind == connections.Firebird {
		s.initializeFirebirdInputs()
		return
	}
	if s.connectionDraft.Kind == connections.Databend {
		s.initializeDatabendInputs()
	}
	if s.connectionDraft.Kind == connections.RabbitMQ {
		s.initializeRabbitMQInputs()
	}
	if s.connectionDraft.Kind == connections.Kafka {
		s.initializeKafkaInputs()
	}
	if s.connectionDraft.Kind == connections.RocketMQ {
		s.initializeRocketMQInputs()
	}
	if s.connectionDraft.Kind == connections.Pulsar {
		s.initializePulsarInputs()
	}
	if s.connectionDraft.Kind == connections.ZooKeeper {
		s.initializeZooKeeperInputs()
	}
	if s.connectionDraft.Kind == connections.Consul {
		a := s.connectionDraft.ConsulOptions
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.Etcd {
		a := s.connectionDraft.EtcdOptions
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.Neo4j {
		a := s.connectionDraft.Neo4jOptions
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.VictoriaMetrics {
		a := s.connectionDraft.VictoriaMetricsOptions
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.InfluxDB {
		a := s.connectionDraft.InfluxDBOptions
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.InfluxDB3 {
		a := s.connectionDraft.InfluxDB3Options
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.DynamoDB {
		a := s.connectionDraft.DynamoDBOptions
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.Milvus {
		a := s.connectionDraft.MilvusOptions
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.Weaviate {
		a := s.connectionDraft.WeaviateOptions
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.ChromaDB {
		a := s.connectionDraft.ChromaOptions
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.Qdrant {
		a := s.connectionDraft.QdrantOptions
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.Meilisearch {
		a := s.connectionDraft.MeilisearchOptions
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.RequestTimeoutSeconds)
	}
	if s.connectionDraft.Kind == connections.Dameng {
		a := s.connectionDraft.DamengOptions
		s.engineNumbers[0], s.engineNumbers[1], s.engineNumbers[2] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.MaxConnections), strconv.Itoa(a.OperationTimeoutSeconds)
		s.sqlMaxConnections = strconv.Itoa(a.SQLMaxConnections)
	}
	if s.connectionDraft.Kind == connections.Redis {
		a, _ := connections.NormalizeRedisOptions(s.connectionDraft.RedisOptions)
		s.connectionDraft.RedisOptions = a
		s.engineNumbers[0], s.engineNumbers[1], s.sqlMaxConnections = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.MaxConnections), strconv.Itoa(a.QueryMaxConnections)
	}
	if s.connectionDraft.Kind == connections.MongoDB {
		a, _ := connections.NormalizeMongoDBOptions(s.connectionDraft.MongoDBOptions)
		s.connectionDraft.MongoDBOptions = a
		s.engineNumbers[0], s.engineNumbers[1], s.sqlMaxConnections = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.MaxConnections), strconv.Itoa(a.QueryMaxConnections)
	}
	if s.connectionDraft.Kind == connections.Oracle {
		a, err := connections.NormalizeOracleOptions(s.connectionDraft.OracleOptions)
		if err == nil {
			s.connectionDraft.OracleOptions = a
		}
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.MaxConnections)
		s.sqlMaxConnections = strconv.Itoa(a.SQLMaxConnections)
	}

	if s.connectionDraft.Kind == connections.DuckDB {
		a, err := connections.NormalizeDuckDBOptions(s.connectionDraft.DuckDBOptions)
		if err == nil {
			s.connectionDraft.DuckDBOptions = a
		}
		s.engineNumbers = [4]string{strconv.Itoa(a.MemoryLimitMB), strconv.Itoa(a.Threads), strconv.Itoa(a.MaxConnections), strconv.Itoa(a.SQLMaxConnections)}
	}
	if s.connectionDraft.Kind == connections.SQLServer {
		a, err := connections.NormalizeSQLServerOptions(s.connectionDraft.SQLServerOptions)
		if err == nil {
			s.connectionDraft.SQLServerOptions = a
		}
		s.engineNumbers[0], s.engineNumbers[1] = strconv.Itoa(a.ConnectTimeoutSeconds), strconv.Itoa(a.MaxConnections)
		s.sqlMaxConnections = strconv.Itoa(a.SQLMaxConnections)
	}
	s.sqliteAttachmentList = ui.ListState{}
	s.sqliteAttachmentRow = -1
	if s.connectionDraft.Kind.IsPostgreSQLFamily() {
		a, err := connections.NormalizePostgreSQLOptions(s.connectionDraft.PostgreSQLOptions)
		if err == nil {
			s.connectionDraft.PostgreSQLOptions = a
		}
		for i, n := range []int{a.ConnectTimeoutSeconds, a.MaxConnections, a.StatementTimeoutMS, a.LockTimeoutMS} {
			s.engineNumbers[i] = strconv.Itoa(n)
		}
		s.sqlMaxConnections = strconv.Itoa(a.SQLMaxConnections)
		if s.connectionDraft.TLSMode == "" {
			s.connectionDraft.TLSMode = "require"
			if s.connectionDraft.Kind == connections.KWDB {
				s.connectionDraft.TLSMode = "disable"
			}
		}
	} else if s.connectionDraft.Kind == connections.SQLite {
		a, err := connections.NormalizeSQLiteOptions(s.connectionDraft.SQLiteOptions)
		if err == nil {
			s.connectionDraft.SQLiteOptions = a
		}
		s.sqliteBusyTimeout = strconv.Itoa(a.BusyTimeoutMS)
		s.sqlMaxConnections = strconv.Itoa(a.SQLMaxConnections)
		s.sqliteMaxConnections = strconv.Itoa(a.MaxConnections)
	}
}

func (s *State) advanceEngineOptions(p *connections.Profile) error {
	if p.Kind == connections.ManticoreSearch {
		return s.advanceManticoreOptions(p)
	}
	if p.Kind == connections.PrestoSQL {
		return s.advancePrestoSQLOptions(p)
	}
	if p.Kind == connections.Firebird {
		return s.advanceFirebirdOptions(p)
	}
	if p.Kind == connections.Databend {
		return s.advanceDatabendOptions(p)
	}
	if p.Kind == connections.RabbitMQ {
		return s.advanceRabbitMQOptions(p)
	}
	if p.Kind == connections.Kafka {
		return s.advanceKafkaOptions(p)
	}
	if p.Kind == connections.RocketMQ {
		return s.advanceRocketMQOptions(p)
	}
	if p.Kind == connections.Pulsar {
		return s.advancePulsarOptions(p)
	}
	if p.Kind == connections.ZooKeeper {
		return s.advanceZooKeeperOptions(p)
	}
	if p.Kind == connections.Trino {
		return s.advanceTrinoOptions(p)
	}
	if p.Kind == connections.TDengine {
		return s.advanceTDengineOptions(p)
	}
	if p.Kind == connections.IoTDB {
		return s.advanceIoTDBOptions(p)
	}
	if p.Kind == connections.HBase {
		return s.advanceHBaseOptions(p)
	}
	if p.Kind == connections.QuestDB {
		return s.advanceQuestDBOptions(p)
	}
	if p.Kind == connections.RQLite {
		return s.advanceRQLiteOptions(p)
	}
	if p.Kind == connections.Turso {
		return s.advanceTursoOptions(p)
	}
	if p.Kind == connections.H2 {
		return s.advanceH2Options(p)
	}
	if p.Kind == connections.Consul {
		return s.advanceConsulOptions(p)
	}
	if p.Kind == connections.Etcd {
		return s.advanceEtcdOptions(p)
	}
	if p.Kind == connections.Neo4j {
		return s.advanceNeo4jOptions(p)
	}
	if p.Kind == connections.VictoriaMetrics {
		return s.advanceVictoriaMetricsOptions(p)
	}
	if p.Kind == connections.InfluxDB {
		return s.advanceInfluxDBOptions(p)
	}
	if p.Kind == connections.InfluxDB3 {
		return s.advanceInfluxDB3Options(p)
	}
	if p.Kind == connections.DynamoDB {
		return s.advanceDynamoDBOptions(p)
	}
	if p.Kind == connections.Milvus {
		return s.advanceMilvusOptions(p)
	}
	if p.Kind == connections.Weaviate {
		return s.advanceWeaviateOptions(p)
	}
	if p.Kind == connections.ChromaDB {
		return s.advanceChromaOptions(p)
	}
	if p.Kind == connections.Qdrant {
		return s.advanceQdrantOptions(p)
	}
	if p.Kind == connections.Meilisearch {
		return s.advanceMeilisearchOptions(p)
	}
	if p.Kind == connections.Dameng {
		return s.advanceDamengOptions(p)
	}
	if p.Kind == connections.Redis {
		values := []*int{&p.RedisOptions.ConnectTimeoutSeconds, &p.RedisOptions.MaxConnections, &p.RedisOptions.QueryMaxConnections}
		for i, raw := range []string{s.engineNumbers[0], s.engineNumbers[1], s.sqlMaxConnections} {
			n, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil {
				return fieldError("最大连接数", "高级", "请输入有效范围内的整数")
			}
			*values[i] = n
		}
		a, err := connections.NormalizeRedisOptions(p.RedisOptions)
		p.RedisOptions = a
		return err
	}
	if p.Kind == connections.MongoDB {
		values := []*int{&p.MongoDBOptions.ConnectTimeoutSeconds, &p.MongoDBOptions.MaxConnections, &p.MongoDBOptions.QueryMaxConnections}
		for i, raw := range []string{s.engineNumbers[0], s.engineNumbers[1], s.sqlMaxConnections} {
			n, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil {
				return fieldError("最大连接数", "高级", "请输入有效范围内的整数")
			}
			*values[i] = n
		}
		a, err := connections.NormalizeMongoDBOptions(p.MongoDBOptions)
		p.MongoDBOptions = a
		return err
	}
	if p.Kind == connections.Oracle {
		values := []*int{&p.OracleOptions.ConnectTimeoutSeconds, &p.OracleOptions.MaxConnections, &p.OracleOptions.SQLMaxConnections}
		for i, raw := range []string{s.engineNumbers[0], s.engineNumbers[1], s.sqlMaxConnections} {
			n, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil {
				return fieldError("最大连接数", "高级", "请输入有效范围内的整数")
			}
			*values[i] = n
		}
		a, err := connections.NormalizeOracleOptions(p.OracleOptions)
		p.OracleOptions = a
		return err
	}

	if p.Kind == connections.DuckDB {
		values := []*int{&p.DuckDBOptions.MemoryLimitMB, &p.DuckDBOptions.Threads, &p.DuckDBOptions.MaxConnections, &p.DuckDBOptions.SQLMaxConnections}
		for i, raw := range s.engineNumbers {
			n, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil {
				return fieldError("DuckDB 运行限制", "高级", "请输入有效范围内的整数")
			}
			*values[i] = n
		}
		a, err := connections.NormalizeDuckDBOptions(p.DuckDBOptions)
		p.DuckDBOptions = a
		return err
	}
	if p.Kind == connections.SQLServer {
		values := []*int{&p.SQLServerOptions.ConnectTimeoutSeconds, &p.SQLServerOptions.MaxConnections, &p.SQLServerOptions.SQLMaxConnections}
		for i, raw := range []string{s.engineNumbers[0], s.engineNumbers[1], s.sqlMaxConnections} {
			n, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil {
				return fieldError("最大连接数", "高级", "请输入有效范围内的整数")
			}
			*values[i] = n
		}
		a, err := connections.NormalizeSQLServerOptions(p.SQLServerOptions)
		p.SQLServerOptions = a
		return err
	}
	if p.Kind.IsPostgreSQLFamily() || p.Kind == connections.SQLite {
		n, err := strconv.Atoi(strings.TrimSpace(s.sqlMaxConnections))
		if err != nil || n < 1 || n > 64 {
			return fieldError("SQL 会话上限", "高级", "SQL 会话上限必须是 1–64 之间的整数")
		}
		if p.Kind.IsPostgreSQLFamily() {
			p.PostgreSQLOptions.SQLMaxConnections = n
		} else {
			p.SQLiteOptions.SQLMaxConnections = n
		}
	}
	switch p.Kind {
	case connections.PostgreSQL, connections.Cloudberry, connections.OpenTenBase, connections.CockroachDB, connections.KWDB, connections.OpenGauss, connections.GaussDB, connections.Kingbase:
		values := [4]int{}
		labels := []string{"连接超时（秒）", "最大连接数", "语句超时（毫秒）", "锁等待超时（毫秒）"}
		for i, raw := range s.engineNumbers {
			n, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil {
				return &FieldError{Field: labels[i], Page: "高级", Message: fmt.Sprintf(locales.Text("%s：请输入有效范围内的整数"), locales.Text(labels[i]))}
			}
			values[i] = n
		}
		p.PostgreSQLOptions.ConnectTimeoutSeconds, p.PostgreSQLOptions.MaxConnections = values[0], values[1]
		p.PostgreSQLOptions.StatementTimeoutMS, p.PostgreSQLOptions.LockTimeoutMS = values[2], values[3]
		a, err := connections.NormalizePostgreSQLOptions(p.PostgreSQLOptions)
		p.PostgreSQLOptions = a
		return err
	case connections.SQLite:
		limit, e := strconv.Atoi(strings.TrimSpace(s.sqliteMaxConnections))
		if e != nil || limit < 1 || limit > 64 {
			return fieldError("后台连接上限", "高级", "后台连接上限必须是 1–64 之间的整数")
		}
		p.SQLiteOptions.MaxConnections = limit
		n, err := strconv.Atoi(strings.TrimSpace(s.sqliteBusyTimeout))
		if err != nil {
			return fieldError("SQLite 锁等待超时", "高级", "锁等待超时必须是有效的非负整数")
		}
		p.SQLiteOptions.BusyTimeoutMS = n
		a, err := connections.NormalizeSQLiteOptions(p.SQLiteOptions)
		p.SQLiteOptions = a // normalization also captures an independent attachment slice
		return err
	}
	return nil
}

func (s *State) connectionEngineOptions(c *ui.Context, width float32, tab string) bool {
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth, fieldWidth := connectionFormLabelWidth, formWidth-connectionFormLabelWidth
	switch s.connectionDraft.Kind {
	case connections.ManticoreSearch:
		return s.manticoreOptions(c, width, tab)
	case connections.PrestoSQL:
		return s.prestoSQLOptions(c, width, tab)
	case connections.Access:
		return s.accessOptions(c, width, tab)
	case connections.DB2:
		return s.db2Options(c, width, tab)
	case connections.Phoenix:
		return s.phoenixOptions(c, width, tab)
	case connections.Dremio:
		return s.dremioOptions(c, width, tab)
	case connections.Xugu, connections.YashanDB, connections.Oscar, connections.Vastbase, connections.GBase8a, connections.GBase8s, connections.GBase8c, connections.HighGo, connections.UXDB, connections.Cache, connections.Vertica:
		return s.schemaAgentOptions(c, width, tab)
	case connections.Kylin:
		return s.kylinOptions(c, width, tab)
	case connections.IRIS:
		return s.irisOptions(c, width, tab)
	case connections.Firebird:
		return s.firebirdOptions(c, width, tab)
	case connections.Databend:
		return s.databendOptions(c, width, tab)
	case connections.ZooKeeper:
		return s.zookeeperOptions(c, width, tab)
	case connections.TDengine:
		return s.tdengineOptions(c, width, tab)
	case connections.IoTDB:
		return s.iotdbOptions(c, width, tab)
	case connections.HBase:
		return s.hbaseOptions(c, width, tab)
	case connections.QuestDB:
		return s.questDBOptions(c, width, tab)
	case connections.RQLite:
		return s.rqliteOptions(c, width, tab)
	case connections.Turso:
		return s.tursoOptions(c, width, tab)
	case connections.H2:
		if tab == "高级" {
			s.h2Advanced(c, width)
			return true
		}
		return false
	case connections.Consul:
		return s.consulOptions(c, width, tab)
	case connections.Etcd:
		return s.etcdOptions(c, width, tab)
	case connections.VictoriaMetrics:
		return s.victoriaMetricsOptions(c, width, tab)
	case connections.InfluxDB:
		return s.influxDBOptions(c, width, tab)
	case connections.InfluxDB3:
		return s.influxDB3Options(c, width, tab)
	case connections.Milvus:
		return s.milvusOptions(c, width, tab)
	case connections.Weaviate:
		return s.weaviateOptions(c, width, tab)
	case connections.ChromaDB:
		return s.chromaOptions(c, width, tab)
	case connections.Qdrant:
		return s.qdrantOptions(c, width, tab)
	case connections.Neo4j:
		return s.neo4jOptions(c, width, tab)
	case connections.Meilisearch:
		return s.meilisearchOptions(c, width, tab)
	case connections.DynamoDB:
		return s.dynamodbOptions(c, width, tab)
	case connections.CouchDB:
		return s.couchdbSSL(c, width, tab)
	case connections.Cassandra:
		return s.cassandraSSL(c, width, tab)
	case connections.Solr:
		return s.solrSSL(c, width, tab)
	case connections.Easysearch:
		return s.easysearchSSL(c, width, tab)
	case connections.Elasticsearch:
		return s.elasticsearchSSL(c, width, tab)
	case connections.MQTT:
		return s.mqttOptions(c, width, tab)
	case connections.RabbitMQ:
		return s.rabbitMQOptions(c, width, tab)
	case connections.Kafka:
		return s.kafkaOptions(c, width, tab)
	case connections.RocketMQ:
		return s.rocketMQOptions(c, width, tab)
	case connections.Pulsar:
		return s.pulsarOptions(c, width, tab)
	case connections.Dameng:
		return s.damengOptions(c, formWidth, tab)
	case connections.Redis:
		return s.redisOptions(c, formWidth, tab)
	case connections.MongoDB:
		return s.mongoDBOptions(c, formWidth, tab)
	case connections.Oracle:
		return s.oracleOptions(c, formWidth, tab)
	case connections.DuckDB:
		if tab == "高级" {
			s.duckDBAdvanced(c, width)
			return true
		}
		return false
	case connections.SQLServer:
		a := &s.connectionDraft.SQLServerOptions
		if tab == "高级" {
			theme.Form(c, formWidth, func() {
				s.editorInputRow(c, "连接超时（秒）", "连接超时（秒）", &s.engineNumbers[0], labelWidth, 120)
				s.editorInputRow(c, "后台连接上限", "后台连接上限", &s.engineNumbers[1], labelWidth, 120)
				s.editorInputRow(c, "SQL 会话上限", "SQL 会话上限", &s.sqlMaxConnections, labelWidth, 120)
				s.editorInputRow(c, "应用名称：", "应用名称", &a.ApplicationName, labelWidth, fieldWidth)
				s.editorInputRow(c, "默认模式：", "默认模式", &a.DefaultSchema, labelWidth, fieldWidth)
				ui.Text(c, locales.Text("默认模式用于导航排序；SQL 中请使用模式名限定对象。"))
			})
			return true
		}
		if tab == "SSL" {
			theme.Form(c, formWidth, func() {
				theme.Field(c, locales.Text("TLS 模式："), func() {
					connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "require", "disable"}, "SQL Server TLS 模式", fieldWidth, false)
				})
				s.nativeTLSFile(c, "CA 证书", "SQL Server CA 证书", &a.CAFile, SQLServerCAFile, fieldWidth)
				s.editorInputRow(c, "证书服务器名", "证书服务器名", &a.ServerName, labelWidth, fieldWidth)
				ui.Text(c, locales.Text("verify-full 校验服务器证书；require 仅加密，disable 关闭 TLS。"))
			})
			return true
		}
		return false
	case connections.Ignite, connections.Ignite3, connections.Hive, connections.Spark, connections.Kyuubi, connections.Impala, connections.NebulaGraph, connections.Exasol:
		if tab != "SSL" {
			return false
		}
		product, _ := connections.Describe(s.connectionDraft.Kind)
		theme.Form(c, formWidth, func() {
			theme.Field(c, locales.Text("TLS 模式："), func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "require", "disable"}, product.Label+" TLS 模式", fieldWidth, false)
			})
			ui.Text(c, locales.Text("verify-full 校验服务器证书；require 仅加密，disable 关闭 TLS。"))
		})
		return true
	case connections.ClickHouse:
		if tab != "SSL" {
			return false
		}
		theme.Form(c, formWidth, func() {
			ui.Text(c, locales.Text("ClickHouse 使用原生 TCP 协议，默认端口 9000；TLS 服务通常使用 9440。"))
			theme.Field(c, locales.Text("TLS 模式："), func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"disable", "require", "verify-full"}, "ClickHouse TLS 模式", fieldWidth, false)
			})
			s.clickHouseTLSFile(c, "CA 证书文件", "ClickHouse CA 证书文件", &s.connectionDraft.ClickHouseOptions.CAFile, ClickHouseCAFile, fieldWidth)
			s.clickHouseTLSFile(c, "客户端证书文件", "ClickHouse 客户端证书文件", &s.connectionDraft.ClickHouseOptions.ClientCertFile, ClickHouseCertificateFile, fieldWidth)
			s.clickHouseTLSFile(c, "客户端私钥文件", "ClickHouse 客户端私钥文件", &s.connectionDraft.ClickHouseOptions.ClientKeyFile, ClickHouseKeyFile, fieldWidth)
			s.editorInputRow(c, "服务器名称", "ClickHouse TLS 服务器名称", &s.connectionDraft.ClickHouseOptions.ServerName, labelWidth, fieldWidth)
			connectionFormCheckbox(c, &s.connectionDraft.ClickHouseOptions.InsecureSkipVerify, "跳过 TLS 证书校验", s.connectionDraft.TLSMode == "verify-full")
		})
		return true
	case connections.Trino:
		if tab == "高级" {
			s.trinoAdvanced(c, formWidth)
			return true
		}
		if tab != "SSL" {
			return false
		}
		a := &s.connectionDraft.TrinoOptions
		theme.Form(c, formWidth, func() {
			ui.Text(c, locales.Text("Trino 通过 HTTP/HTTPS 连接；使用密码时必须启用 HTTPS。"))
			oldTLS := s.connectionDraft.TLSMode
			theme.Field(c, locales.Text("TLS 模式："), func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "disable"}, "Trino TLS 模式", fieldWidth, false)
			})
			if oldTLS != s.connectionDraft.TLSMode {
				s.cancelMySQLConnectionTest()
				s.engineFileVersion++
			}
			theme.Field(c, locales.Text("CA 证书"), func() {
				ui.Row(c).Gap(connectionFormBrowseGap).Children(func() {
					s.formTextInput(c, &a.CAFile, "Trino CA 证书", fieldWidth-connectionFormBrowseGap-connectionFormBrowseSize, false, false)
					connectionFormBrowse(c, "选择 Trino CA 证书", s.engineFilePicker == nil || s.connectionDraft.TLSMode == "disable", func() { s.engineFilePicker(TrinoCAFile, -1, s.engineFileVersion) })
				})
			})
			s.editorInputRow(c, "证书服务器名", "证书服务器名", &a.ServerName, labelWidth, fieldWidth)
		})
		return true
	case connections.StarRocks:
		if tab != "SSL" {
			return false
		}
		a := &s.connectionDraft.StarRocksOptions
		theme.Form(c, formWidth, func() {
			ui.Text(c, locales.Text("StarRocks 的 FE 查询端口默认为 9030。"))
			theme.Field(c, locales.Text("TLS 模式："), func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "disable"}, "StarRocks TLS 模式", fieldWidth, false)
			})
			s.nativeTLSFile(c, "CA 证书", "StarRocks CA 证书", &a.CAFile, StarRocksCAFile, fieldWidth)
			s.editorInputRow(c, "证书服务器名", "证书服务器名", &a.ServerName, labelWidth, fieldWidth)
			ui.Text(c, locales.Text("verify-full 校验证书链和主机名；disable 关闭 TLS。"))
		})
		return true
	case connections.Doris:
		if tab != "SSL" {
			return false
		}
		a := &s.connectionDraft.DorisOptions
		theme.Form(c, formWidth, func() {
			ui.Text(c, locales.Text("Apache Doris 的 FE 查询端口默认为 9030。"))
			theme.Field(c, locales.Text("TLS 模式："), func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "disable"}, "Doris TLS 模式", fieldWidth, false)
			})
			s.nativeTLSFile(c, "CA 证书", "Doris CA 证书", &a.CAFile, DorisCAFile, fieldWidth)
			s.editorInputRow(c, "证书服务器名", "证书服务器名", &a.ServerName, labelWidth, fieldWidth)
			ui.Text(c, locales.Text("verify-full 校验证书链和主机名；disable 关闭 TLS。"))
		})
		return true
	case connections.SelectDB:
		a := &s.connectionDraft.SelectDBOptions
		if tab == "高级" {
			theme.Form(c, formWidth, func() {
				s.editorInputRow(c, "目录", "SelectDB 目录", &a.Catalog, labelWidth, fieldWidth)
			})
			return true
		}
		if tab != "SSL" {
			return false
		}
		theme.Form(c, formWidth, func() {
			ui.Text(c, locales.Text("SelectDB 的 FE 查询端口默认为 9030。"))
			theme.Field(c, locales.Text("TLS 模式："), func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "disable"}, "SelectDB TLS 模式", fieldWidth, false)
			})
			s.nativeTLSFile(c, "CA 证书", "SelectDB CA 证书", &a.CAFile, SelectDBCAFile, fieldWidth)
			s.editorInputRow(c, "证书服务器名", "证书服务器名", &a.ServerName, labelWidth, fieldWidth)
			ui.Text(c, locales.Text("verify-full 校验证书链和主机名；disable 关闭 TLS。"))
		})
		return true
	case connections.PostgreSQL, connections.Cloudberry, connections.OpenTenBase, connections.CockroachDB, connections.KWDB, connections.OpenGauss, connections.GaussDB, connections.Kingbase:
		a := &s.connectionDraft.PostgreSQLOptions
		descriptor, _ := connections.Describe(s.connectionDraft.Kind)
		product := descriptor.Label
		if s.connectionDraft.Kind == connections.CockroachDB {
			product = "CockroachDB"
		} else if s.connectionDraft.Kind == connections.Kingbase {
			product = "KingbaseES"
		} else if s.connectionDraft.Kind.IsGaussFamily() {
			product = "openGauss"
			if s.connectionDraft.Kind == connections.GaussDB {
				product = "GaussDB"
			}
		}
		switch tab {
		case "高级":
			theme.Form(c, formWidth, func() {
				if s.connectionDraft.Kind == connections.GaussDB {
					s.editorInputRow(c, "其他端点：", "GaussDB 其他端点", &s.connectionDraft.GaussDBOptions.AdditionalEndpoints, labelWidth, fieldWidth)
					theme.Field(c, locales.Text("目标会话："), func() {
						connectionFormSelect(c, &s.connectionDraft.GaussDBOptions.TargetSessionAttrs, []string{"read-write", "read-only", "any", "primary", "standby", "prefer-standby"}, "GaussDB 目标会话", fieldWidth, false)
					})
					ui.Text(c, locales.Text("其他端点用逗号分隔；IPv6 和端口写作 [地址]:端口。"))
				}
				for i, label := range []string{"连接超时（秒）", "最大连接数", "语句超时（毫秒）", "锁等待超时（毫秒）"} {
					if i == 3 && (s.connectionDraft.Kind.IsGaussFamily() || s.connectionDraft.Kind == connections.Kingbase || s.connectionDraft.Kind == connections.KWDB) {
						continue
					}
					display := label
					if i == 1 {
						display = "后台连接上限"
					}
					s.editorInputRow(c, display+"：", label, &s.engineNumbers[i], labelWidth, 120)
				}
				s.editorInputRow(c, "SQL 会话上限", "SQL 会话上限", &s.sqlMaxConnections, labelWidth, 120)
				s.editorInputRow(c, "应用名称：", "应用名称", &a.ApplicationName, labelWidth, fieldWidth)
				if s.connectionDraft.Kind == connections.PostgreSQL {
					s.editorInputRow(c, "备份工具目录：", "PostgreSQL 工具目录", &a.ToolsDirectory, labelWidth, fieldWidth)
				}
				s.editorInputRow(c, "默认模式：", "默认模式", &a.DefaultSchema, labelWidth, fieldWidth)
				if s.connectionDraft.Kind.IsGaussFamily() || s.connectionDraft.Kind == connections.Kingbase || s.connectionDraft.Kind == connections.KWDB {
					ui.Text(c, locales.Text("锁等待使用服务器配置；默认模式在每条物理连接初始化。"))
				} else {
					ui.Text(c, locales.Text("语句及锁等待超时为 0 时不设置超时；默认模式在每条物理连接初始化。"))
				}
			})
		case "SSL":
			theme.Form(c, formWidth, func() {
				theme.Field(c, locales.Text("TLS 模式"), func() {

					modes := []string{"disable", "prefer", "require", "verify-ca", "verify-full"}
					if s.connectionDraft.Kind == connections.Kingbase {
						modes = []string{"disable", "require", "verify-ca", "verify-full"}
					}
					connectionFormSelect(c, &s.connectionDraft.TLSMode, modes, product+" TLS 模式", fieldWidth, false)
				})
				for _, f := range []struct {
					name  string
					value *string
					kind  EngineFile
				}{
					{"CA 证书", &a.CAFile, PostgreSQLCAFile},
					{"客户端证书", &a.CertificateFile, PostgreSQLCertificateFile},
					{"客户端密钥", &a.KeyFile, PostgreSQLKeyFile},
				} {
					theme.Field(c, locales.Text(f.name), func() {
						ui.Row(c).Gap(0).FillWidth().AlignItems(ui.Center).Children(func() {

							s.formTextInput(c, f.value, product+" "+f.name, fieldWidth-29, false, false)
							ui.Box(c).Width(connectionFormBrowseGap)
							connectionFormBrowse(c, "选择 "+product+" "+f.name, s.engineFilePicker == nil, func() {
								if s.engineFilePicker != nil {
									s.engineFilePicker(f.kind, -1, s.engineFileVersion)
								}
							})
						})
					})
				}
				ui.Text(c, locales.Text("verify-full 校验证书链和主机名；客户端证书与密钥必须成对设置。"))
			})
		case "SSH", "HTTP":
			ui.Text(c, locales.Text("此引擎的隧道尚未实现。")).Width(formWidth)
		default:
			return false
		}
	case connections.SQLite:
		a := &s.connectionDraft.SQLiteOptions
		switch tab {
		case "高级":
			ui.Column(c).Width(formWidth).Gap(8).Children(func() {
				connectionFormCheckbox(c, &a.ReadOnly, "只读连接", false)
				connectionFormCheckbox(c, &a.RequireExisting, "要求主数据库文件已存在", false)
				connectionFormCheckbox(c, &a.ForeignKeys, "启用外键约束", false)
				s.editorInputRow(c, "锁等待超时（毫秒）", "SQLite 锁等待超时", &s.sqliteBusyTimeout, labelWidth, 120)
				s.editorInputRow(c, "后台连接上限", "后台连接上限", &s.sqliteMaxConnections, labelWidth, 120)
				s.editorInputRow(c, "SQL 会话上限", "SQL 会话上限", &s.sqlMaxConnections, labelWidth, 120)
				ui.Text(c, locales.Text("取消要求文件存在后，连接时可创建主数据库；只读连接始终要求文件存在。"))
			})
		case "附加的数据库":
			s.connectionSQLiteAttachments(c, formWidth)
		case "HTTP":
			ui.Text(c, locales.Text("此引擎的隧道尚未实现。")).Width(formWidth)
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func (s *State) connectionSQLiteAttachments(c *ui.Context, width float32) {
	a := &s.connectionDraft.SQLiteOptions
	ui.Column(c).Width(width).Gap(8).Children(func() {
		s.sqliteAttachmentList.Selected = &s.sqliteAttachmentRow
		theme.Table(c, &s.sqliteAttachmentList, []ui.TableColumn{
			{Title: locales.Text("名称"), Width: 130}, {Title: locales.Text("数据库文件"), Width: width - 220}, {Title: locales.Text("只读"), Width: 85},
		}, len(a.Attachments), func(row, col int) {
			v := a.Attachments[row]
			text := v.Name
			if col == 1 {
				text = v.File
			}
			if col == 2 {
				text = ""
				if v.ReadOnly {
					text = locales.Text("只读")
				}
			}
			ui.Text(c, text).SingleLine().Tooltip(text)
		}).Height(150)
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, locales.Text("添加附加库")).Disabled(len(a.Attachments) >= 10).Clicked() {
				s.engineFileVersion++
				a.Attachments = append(a.Attachments, connections.SQLiteAttachment{})
				s.sqliteAttachmentRow = len(a.Attachments) - 1
			}
			if ui.Button(c, locales.Text("移除附加库")).Disabled(s.sqliteAttachmentRow < 0 || s.sqliteAttachmentRow >= len(a.Attachments)).Clicked() {
				s.engineFileVersion++
				i := s.sqliteAttachmentRow
				a.Attachments = append(a.Attachments[:i:i], a.Attachments[i+1:]...)
				s.sqliteAttachmentRow = min(i, len(a.Attachments)-1)
			}
		})
		if i := s.sqliteAttachmentRow; i >= 0 && i < len(a.Attachments) {
			v := &a.Attachments[i]
			s.editorInputRow(c, "附加库名称：", "附加库名称", &v.Name, connectionFormLabelWidth, width-connectionFormLabelWidth)
			connectionFormRow(c).Children(func() {
				ui.Text(c, locales.Text("数据库文件")).Width(connectionFormLabelWidth)
				s.formTextInput(c, &v.File, "附加库文件", width-connectionFormLabelWidth-29, false, false)
				ui.Box(c).Width(connectionFormBrowseGap)
				connectionFormBrowse(c, "选择附加库文件", s.engineFilePicker == nil, func() {
					if s.engineFilePicker != nil {
						s.engineFilePicker(SQLiteAttachedFile, i, s.engineFileVersion)
					}
				})
			})
			connectionFormCheckbox(c, &v.ReadOnly, "附加库只读", false)
		}
		ui.Text(c, locales.Text("最多 10 个附加库，名称唯一；连接时不会创建附加文件。SQL 请使用附加库名限定对象。"))
	})
}
