package shell

import "github.com/nyakang/nyadb/internal/ui/connectioneditor"

type EngineFile = connectioneditor.EngineFile

const (
	DB2ServerCertificateFile = connectioneditor.DB2ServerCertificateFile
	GBase8cCAFile            = connectioneditor.GBase8cCAFile
	HighGoCAFile             = connectioneditor.HighGoCAFile
	VastbaseCAFile           = connectioneditor.VastbaseCAFile
	VastbaseCertificateFile  = connectioneditor.VastbaseCertificateFile
	VastbaseKeyFile          = connectioneditor.VastbaseKeyFile
)
const SchemaAgentDriverPackageFile = connectioneditor.SchemaAgentDriverPackageFile

const (
	AccessDriverPackageFile    = connectioneditor.AccessDriverPackageFile
	AccessMainFile             = connectioneditor.AccessMainFile
	DB2DriverPackageFile       = connectioneditor.DB2DriverPackageFile
	PhoenixDriverPackageFile   = connectioneditor.PhoenixDriverPackageFile
	DremioDriverPackageFile    = connectioneditor.DremioDriverPackageFile
	KylinDriverPackageFile     = connectioneditor.KylinDriverPackageFile
	IRISDriverPackageFile      = connectioneditor.IRISDriverPackageFile
	FirebirdDriverPackageFile  = connectioneditor.FirebirdDriverPackageFile
	PrestoSQLDriverPackageFile = connectioneditor.PrestoSQLDriverPackageFile
	PrestoSQLTrustStoreFile    = connectioneditor.PrestoSQLTrustStoreFile
	PrestoSQLKeyStoreFile      = connectioneditor.PrestoSQLKeyStoreFile
	DatabendDriverPackageFile  = connectioneditor.DatabendDriverPackageFile
	DatabendCAFile             = connectioneditor.DatabendCAFile
	DatabendCertificateFile    = connectioneditor.DatabendCertificateFile
	DatabendKeyFile            = connectioneditor.DatabendKeyFile
	ZooKeeperDriverPackageFile = connectioneditor.ZooKeeperDriverPackageFile
	ZooKeeperCAFile            = connectioneditor.ZooKeeperCAFile
	ZooKeeperCertificateFile   = connectioneditor.ZooKeeperCertificateFile
	ZooKeeperKeyFile           = connectioneditor.ZooKeeperKeyFile
	TrinoDriverPackageFile     = connectioneditor.TrinoDriverPackageFile
	TrinoCAFile                = connectioneditor.TrinoCAFile
	RQLiteCAFile               = connectioneditor.RQLiteCAFile
	RQLiteCertificateFile      = connectioneditor.RQLiteCertificateFile
	RQLiteKeyFile              = connectioneditor.RQLiteKeyFile
	ConsulCAFile               = connectioneditor.ConsulCAFile
	ConsulCertificateFile      = connectioneditor.ConsulCertificateFile
	ConsulKeyFile              = connectioneditor.ConsulKeyFile
	SQLiteAttachedFile         = connectioneditor.SQLiteAttachedFile
	SQLiteMainFile             = connectioneditor.SQLiteMainFile
	DuckDBMainFile             = connectioneditor.DuckDBMainFile
	H2MainFile                 = connectioneditor.H2MainFile
	H2NewFile                  = connectioneditor.H2NewFile
	H2DriverPackageFile        = connectioneditor.H2DriverPackageFile
	H2TLSCAFile                = connectioneditor.H2TLSCAFile
	H2CustomJARFile            = connectioneditor.H2CustomJARFile
	DuckDBLibraryFile          = connectioneditor.DuckDBLibraryFile
	PostgreSQLCAFile           = connectioneditor.PostgreSQLCAFile
	PostgreSQLCertificateFile  = connectioneditor.PostgreSQLCertificateFile
	PostgreSQLKeyFile          = connectioneditor.PostgreSQLKeyFile
	DamengLibraryFile          = connectioneditor.DamengLibraryFile
	DamengCAFile               = connectioneditor.DamengCAFile
	DamengCertificateFile      = connectioneditor.DamengCertificateFile
	DamengKeyFile              = connectioneditor.DamengKeyFile
	EtcdCAFile                 = connectioneditor.EtcdCAFile
	EtcdCertificateFile        = connectioneditor.EtcdCertificateFile
	EtcdKeyFile                = connectioneditor.EtcdKeyFile
	Neo4jCAFile                = connectioneditor.Neo4jCAFile
	Neo4jCertificateFile       = connectioneditor.Neo4jCertificateFile
	Neo4jKeyFile               = connectioneditor.Neo4jKeyFile
	IoTDBCAFile                = connectioneditor.IoTDBCAFile
	IoTDBCertificateFile       = connectioneditor.IoTDBCertificateFile
	IoTDBKeyFile               = connectioneditor.IoTDBKeyFile
	ClickHouseCAFile           = connectioneditor.ClickHouseCAFile
	ClickHouseCertificateFile  = connectioneditor.ClickHouseCertificateFile
	ClickHouseKeyFile          = connectioneditor.ClickHouseKeyFile
	RabbitMQCAFile             = connectioneditor.RabbitMQCAFile
	RabbitMQCertificateFile    = connectioneditor.RabbitMQCertificateFile
	RabbitMQKeyFile            = connectioneditor.RabbitMQKeyFile
	KafkaCAFile                = connectioneditor.KafkaCAFile
	KafkaCertificateFile       = connectioneditor.KafkaCertificateFile
	KafkaKeyFile               = connectioneditor.KafkaKeyFile
	PulsarCAFile               = connectioneditor.PulsarCAFile
	PulsarCertificateFile      = connectioneditor.PulsarCertificateFile
	PulsarKeyFile              = connectioneditor.PulsarKeyFile
	MQTTCAFile                 = connectioneditor.MQTTCAFile
	MQTTCertificateFile        = connectioneditor.MQTTCertificateFile
	MQTTKeyFile                = connectioneditor.MQTTKeyFile
	MeilisearchCAFile          = connectioneditor.MeilisearchCAFile
	MeilisearchCertificateFile = connectioneditor.MeilisearchCertificateFile
	MeilisearchKeyFile         = connectioneditor.MeilisearchKeyFile
	QdrantCAFile               = connectioneditor.QdrantCAFile
	QdrantCertificateFile      = connectioneditor.QdrantCertificateFile
	QdrantKeyFile              = connectioneditor.QdrantKeyFile
	WeaviateCAFile             = connectioneditor.WeaviateCAFile
	WeaviateCertificateFile    = connectioneditor.WeaviateCertificateFile
	WeaviateKeyFile            = connectioneditor.WeaviateKeyFile
	MilvusCAFile               = connectioneditor.MilvusCAFile
	MilvusCertificateFile      = connectioneditor.MilvusCertificateFile
	MilvusKeyFile              = connectioneditor.MilvusKeyFile
	ChromaCAFile               = connectioneditor.ChromaCAFile
	ChromaCertificateFile      = connectioneditor.ChromaCertificateFile
	ChromaKeyFile              = connectioneditor.ChromaKeyFile
	StarRocksCAFile            = connectioneditor.StarRocksCAFile
	DorisCAFile                = connectioneditor.DorisCAFile
	SelectDBCAFile             = connectioneditor.SelectDBCAFile
	HBaseCAFile                = connectioneditor.HBaseCAFile
	HBaseCertificateFile       = connectioneditor.HBaseCertificateFile
	HBaseKeyFile               = connectioneditor.HBaseKeyFile
	TDengineCAFile             = connectioneditor.TDengineCAFile
	ElasticsearchCAFile        = connectioneditor.ElasticsearchCAFile
	EasysearchCAFile           = connectioneditor.EasysearchCAFile
	SolrCAFile                 = connectioneditor.SolrCAFile
	CouchDBCAFile              = connectioneditor.CouchDBCAFile
	InfluxDBCAFile             = connectioneditor.InfluxDBCAFile
	InfluxDB3CAFile            = connectioneditor.InfluxDB3CAFile
	VictoriaMetricsCAFile      = connectioneditor.VictoriaMetricsCAFile
	CassandraCAFile            = connectioneditor.CassandraCAFile
	SQLServerCAFile            = connectioneditor.SQLServerCAFile
	MongoDBCAFile              = connectioneditor.MongoDBCAFile
	RedisCAFile                = connectioneditor.RedisCAFile
	RedisSentinelCAFile        = connectioneditor.RedisSentinelCAFile
	QuestDBCAFile              = connectioneditor.QuestDBCAFile
	OracleCAFile               = connectioneditor.OracleCAFile
	DynamoDBCAFile             = connectioneditor.DynamoDBCAFile
)

func (s *State) SetEngineFilePicker(pick func(EngineFile, int, uint64)) {
	s.connectionEditor.SetEngineFilePicker(pick)
}
func (s *State) EngineFileVersion() uint64 { return s.connectionEditor.EngineFileVersion() }
func (s *State) SelectEngineFile(kind EngineFile, row int, version uint64, path string) {
	s.connectionEditor.SelectEngineFile(kind, row, version, path)
}
func (s *State) EngineFilePickerError(version uint64) {
	s.connectionEditor.EngineFilePickerError(version)
}

func (s *State) SetDriverPackages(service connectioneditor.DriverPackages) {
	s.connectionEditor.SetDriverPackages(service)
}
