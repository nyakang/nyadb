// Package connectioneditor owns connection form drafts and their lifecycle.
// The workbench supplies services and host callbacks; no storage driver or
// database session is owned by this package.
package connectioneditor

import (
	"context"
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/credentials"
	"github.com/nyakang/nyadb/internal/transport"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

// Dependencies binds configuration, vault and connection-test services to the
// editor. Host callbacks run on the UI thread after transient secrets and
// pending work have been cleared.
type Dependencies struct {
	EditFocus              *string
	EditTarget             func(theme.EditTarget)
	TestConnection         func(context.Context, connections.Profile, string) error
	InitialSQLStore        InitialSQLStore
	CleanupInitialSQL      func([]string) error
	DriverPackages         DriverPackages
	ResolveSSHAgentSocket  func(string) string
	ListSSHAgentIdentities func(context.Context, string) ([]connections.SSHAgentIdentity, error)

	Profiles        *connections.Service
	Vault           credentials.Vault
	ValidateMySQL   func(connections.ActiveSettings, string) error
	TunnelSecrets   *credentials.TunnelStore
	TestMySQLTunnel func(context.Context, connections.ActiveSettings, string, transport.Secrets) error
	TestMySQL       func(context.Context, connections.ActiveSettings, string) error
	Saved           func(connections.Profile)
	Back            func()
	Cancel          func()
}

// State is owned by the UI thread. Background tests return immutable results;
// native picker completions are guarded by the editing session's version.
type State struct {
	resolveSSHAgentSocket                                          func(string) string
	listSSHAgentIdentities                                         func(context.Context, string) ([]connections.SSHAgentIdentity, error)
	sshAgentDiscovery                                              sshAgentDiscovery
	prestosqlNumbers                                               [4]string
	prestosqlSecrets                                               [4]string
	prestosqlDriverChoice, prestosqlTLSChoice                      string
	prestosqlRemoveOpen                                            bool
	prestosqlRemoveOriginal                                        *connections.ManagedDriver
	accessNumbers                                                  [2]string
	accessDriverChoice                                             string
	db2Numbers                                                     [2]string
	phoenixNumbers                                                 [2]string
	dremioNumbers                                                  [2]string
	schemaAgentNumbers                                             [2]string
	schemaAgentDriverChoice                                        string
	kylinNumbers                                                   [2]string
	irisNumbers                                                    [2]string
	db2DriverChoice                                                string
	phoenixDriverChoice                                            string
	dremioDriverChoice                                             string
	kylinDriverChoice                                              string
	irisDriverChoice                                               string
	firebirdNumbers                                                [5]string
	firebirdDialectChoice, firebirdDriverChoice                    string
	databendNumbers                                                [7]string
	databendAuthChoice, databendTLSChoice, databendDriverChoice    string
	zookeeperNumbers                                               [4]string
	zookeeperAuthChoice, zookeeperTLSChoice, zookeeperDriverChoice string
	trinoNumbers                                                   [6]string
	trinoModeChoice, trinoDriverChoice                             string
	rqliteNumbers                                                  [8]string
	rqliteAuthChoice, rqliteTLSChoice, rqliteConsistencyChoice     string
	driverPackages                                                 DriverPackages
	driverWork                                                     driverWork
	h2Numbers                                                      [6]string
	h2ModeChoice, h2ProfileChoice, h2DriverChoice                  string
	h2CustomBase, h2CustomClass                                    string
	h2CustomPaths                                                  []string
	consulAuthChoice, consulTLSChoice, consulConsistencyChoice     string
	etcdAuthChoice, etcdPrefixChoice, etcdTLSChoice                string
	neo4jAuthChoice                                                string
	neo4jProtocolChoice                                            string
	neo4jTLSChoice                                                 string

	victoriaMetricsAuthChoice                                             string
	influxDB3AuthChoice                                                   string
	influxDBVersionChoice, influxDBLanguageChoice, influxDBAuthChoice     string
	milvusAuthChoice                                                      string
	weaviateAuthChoice                                                    string
	chromaAuthChoice                                                      string
	qdrantAuthChoice                                                      string
	meilisearchAuthChoice                                                 string
	elasticsearchAuthChoice                                               string
	easysearchAuthChoice                                                  string
	solrAuthChoice                                                        string
	cassandraAuthChoice                                                   string
	couchdbAuthChoice                                                     string
	redisSentinelPassword                                                 string
	redisSaveSentinelPassword                                             bool
	redisHadSentinelPassword                                              bool
	engineNumbers                                                         [4]string
	iotdbRetryMax, iotdbTimeZone, iotdbNodeURLs                           string
	iotdbCAFile, iotdbClientCertFile, iotdbClientKeyFile, iotdbServerName string
	hbaseCAFile, hbaseClientCertFile, hbaseClientKeyFile, hbaseServerName string
	sqliteBusyTimeout                                                     string
	sqlMaxConnections                                                     string
	sqliteMaxConnections                                                  string
	sqliteAttachmentList                                                  ui.ListState
	sqliteAttachmentRow                                                   int
	engineFileVersion                                                     uint64
	engineFilePicker                                                      func(EngineFile, int, uint64)
	uriOpen                                                               bool
	uriReturn, uriConfirm                                                 bool
	validationField                                                       string
	validationErrorField                                                  string
	editFocus                                                             *string
	editTarget                                                            func(theme.EditTarget)
	uriGroup, uriText, uriError                                           string
	initialSQLRequest                                                     uint64
	initialSQLResults                                                     <-chan initialSQLResult

	initialSQLStore      InitialSQLStore
	cleanupInitialSQL    func([]string) error
	initialSQLSavedText  string
	initialSQLLoadFailed bool
	customDatabaseName   string

	tunnelSecrets             *credentials.TunnelStore
	mysqlTunnelTester         func(context.Context, connections.ActiveSettings, string, transport.Secrets) error
	mysqlSaveTunnelSecrets    bool
	tunnelSecretsLoadFailed   bool
	connectionEditorTab       int
	connectionDraft           connections.Profile
	connectionPort            string
	mysqlAdvancedNumbers      [5]string
	mysqlCompatibilityVisible bool
	mysqlDatabaseTable        ui.ListState
	mysqlInitialQuery         string
	mysqlInitialQueryPreview  string
	mysqlInitialQueryDraft    string
	mysqlInitialQueryOpen     bool
	mysqlInitialQueryError    string
	mysqlSSLPassphrase        string
	mysqlSSLSessionVersion    uint64
	mysqlSSHPort              string
	mysqlSSHPassword          string
	mysqlSSHPassphrase        string
	mysqlSSHSessionVersion    uint64
	mysqlHTTPSubtab           int
	mysqlHTTPProxyPort        string
	mysqlHTTPPassword         string
	mysqlHTTPProxyPassword    string
	mysqlHTTPPassphrase       string
	mysqlHTTPSessionVersion   uint64
	connectionSecret          string
	// DynamoDB keeps its optional STS session token beside the secret access
	// key. Both values are short-lived editor state and are stored together in
	// the vault only when Save credentials is checked.
	dynamodbSessionToken         string
	connectionSavePassword       bool
	credentialVault              credentials.Vault
	connectionPasswordLoadFailed bool
	connectionError              string
	connectionProfilesVisible    bool
	connectionActiveConfig       int
	connectionActiveTarget       int // Active for future sessions, independent of highlighted row.
	connectionMainConfig         connectionEditorSnapshot
	connectionOtherConfigs       []connectionEditorSnapshot

	connectionNameFocusPending bool

	connectionTesting        bool
	connectionTestMessage    string
	connectionTestGeneration uint64
	connectionTestCancel     context.CancelFunc
	connectionTestResults    <-chan mysqlTestResult
	connectionTester         func(context.Context, connections.Profile, string) error
	mysqlConnectionTester    mysqlConnectionTester

	sqliteFilePicker    func()
	mysqlSettingsPicker func()
	mysqlSSLFilePicker  func(MySQLSSLFile)
	mysqlSSHKeyPicker   func()
	mysqlHTTPFilePicker func(MySQLHTTPFile)
	active              bool
	profileService      *connections.Service
	validateMySQL       func(connections.ActiveSettings, string) error
	saved               func(connections.Profile)
	back                func()
	canceled            func()
}

func New(deps Dependencies) *State {
	return &State{editFocus: deps.EditFocus, editTarget: deps.EditTarget, tunnelSecrets: deps.TunnelSecrets, mysqlTunnelTester: deps.TestMySQLTunnel, profileService: deps.Profiles, credentialVault: deps.Vault,
		initialSQLStore: deps.InitialSQLStore, cleanupInitialSQL: deps.CleanupInitialSQL,
		driverPackages:        deps.DriverPackages,
		resolveSSHAgentSocket: deps.ResolveSSHAgentSocket, listSSHAgentIdentities: deps.ListSSHAgentIdentities,
		validateMySQL: deps.ValidateMySQL, connectionTester: deps.TestConnection, mysqlConnectionTester: deps.TestMySQL,
		saved: deps.Saved, back: deps.Back, canceled: deps.Cancel}
}

func (s *State) SetProfileService(service *connections.Service) { s.profileService = service }

// Draft returns the current, non-secret profile draft. Raw numeric inputs and
// all passwords remain separate. Do not retain the draft across editor opens.
func (s *State) Draft() *connections.Profile { return &s.connectionDraft }
func (s *State) Error() string               { return s.connectionError }
func (s *State) Active() bool                { return s.active }
func (s *State) Testing() bool               { return s.connectionTesting }
func (s *State) DriverBusy() bool            { return s.driverWork.results != nil }
func (s *State) InitialQueryOpen() bool      { return s.mysqlInitialQueryOpen }

// OpenNew starts a fresh draft with the selected database's defaults.
func (s *State) OpenNew(kind connections.Kind, group string) error {
	s.Close()
	draft, err := connections.Defaults(kind)
	if err != nil {
		return err
	}
	draft.GroupName = group
	s.connectionDraft = draft
	s.initializeInputs()
	s.connectionSavePassword = kind.IsMySQLFamily() && s.credentialVault != nil
	s.connectionEditorTab = 0
	s.connectionNameFocusPending = true
	s.active = true
	s.RefreshDriverPackages()
	return nil
}

// OpenProfile restores saved configurations and vault passwords for editing.
func (s *State) OpenProfile(profile connections.Profile) {
	s.Close()
	profile.SQLiteOptions.Attachments = append([]connections.SQLiteAttachment(nil), profile.SQLiteOptions.Attachments...)
	s.connectionDraft = profile
	s.initializeInputs()
	s.connectionNameFocusPending = true
	s.connectionEditorTab = 0
	s.active = true
	s.initializeConnectionConfigurations()
	s.loadInitialSQL()
	if profile.Kind.IsMySQLFamily() {
		s.loadSavedConnectionPasswords()
		s.loadTunnelSecrets()
	} else if profile.Kind == connections.ManticoreSearch || profile.Kind == connections.PrestoSQL || profile.Kind == connections.Databend || profile.Kind == connections.Access || profile.Kind == connections.Dremio || profile.Kind == connections.IRIS || profile.Kind == connections.Xugu || profile.Kind == connections.YashanDB || profile.Kind == connections.Kylin || profile.Kind == connections.DB2 || profile.Kind == connections.Firebird || profile.Kind == connections.TDengine || profile.Kind == connections.IoTDB || profile.Kind == connections.HBase || profile.Kind == connections.QuestDB || profile.Kind == connections.RQLite || profile.Kind == connections.Turso || profile.Kind == connections.H2 || profile.Kind.IsIgnite() || profile.Kind.IsHiveServer2() || profile.Kind == connections.NebulaGraph || profile.Kind == connections.Exasol || profile.Kind.IsPostgreSQLFamily() || profile.Kind == connections.ZooKeeper || profile.Kind == connections.Consul || profile.Kind == connections.Etcd || profile.Kind == connections.Neo4j || profile.Kind == connections.VictoriaMetrics || profile.Kind == connections.InfluxDB || profile.Kind == connections.InfluxDB3 || profile.Kind == connections.Milvus || profile.Kind == connections.Weaviate || profile.Kind == connections.ChromaDB || profile.Kind == connections.Qdrant || profile.Kind == connections.Meilisearch || profile.Kind == connections.CouchDB || profile.Kind == connections.Cassandra || profile.Kind == connections.Solr || profile.Kind == connections.Elasticsearch || profile.Kind == connections.Easysearch || profile.Kind == connections.ClickHouse || profile.Kind == connections.Doris || profile.Kind == connections.SelectDB || profile.Kind == connections.StarRocks || profile.Kind == connections.Trino || profile.Kind == connections.SQLServer || profile.Kind == connections.Oracle || profile.Kind == connections.Dameng || profile.Kind == connections.MongoDB || profile.Kind == connections.Redis || profile.Kind == connections.DynamoDB {
		s.loadSavedConnectionPasswords()
	}
	s.RefreshDriverPackages()
}

func (s *State) initializeInputs() {
	if s.connectionDraft.Kind == connections.ManticoreSearch {
		s.initializeManticoreInputs()
	}
	if s.connectionDraft.Kind == connections.PrestoSQL {
		s.initializePrestoSQLInputs()
	}
	if s.connectionDraft.Kind == connections.Trino {
		s.initializeTrinoInputs()
	}
	if s.connectionDraft.Kind == connections.TDengine {
		s.initializeTDengineInputs()
	}
	if s.connectionDraft.Kind == connections.IoTDB {
		s.initializeIoTDBInputs()
	}
	if s.connectionDraft.Kind == connections.HBase {
		s.initializeHBaseInputs()
	}
	if s.connectionDraft.Kind == connections.QuestDB {
		s.initializeQuestDBInputs()
	}
	if s.connectionDraft.Kind == connections.RQLite {
		s.initializeRQLiteInputs()
	}
	if s.connectionDraft.Kind == connections.Turso {
		s.engineNumbers = initializeTursoInputs(s.connectionDraft.TursoOptions)
	}
	if s.connectionDraft.Kind == connections.H2 {
		s.initializeH2Inputs()
	}
	if s.connectionDraft.Kind == connections.Consul {
		s.consulAuthChoice = consulAuthCaption(s.connectionDraft.ConsulOptions.Auth)
		s.consulTLSChoice = neo4jTLSCaption(s.connectionDraft.TLSMode)
		s.consulConsistencyChoice = consulConsistencyCaption(s.connectionDraft.ConsulOptions.Consistency)
	}
	if s.connectionDraft.Kind == connections.Etcd {
		s.etcdAuthChoice = etcdAuthCaption(s.connectionDraft.EtcdOptions.Auth)
		s.etcdPrefixChoice = etcdPrefixCaption(s.connectionDraft.EtcdOptions.PrefixEncoding)
		s.etcdTLSChoice = neo4jTLSCaption(s.connectionDraft.TLSMode)
	}
	if s.connectionDraft.Kind == connections.Neo4j {
		s.neo4jAuthChoice = neo4jAuthCaption(s.connectionDraft.Neo4jOptions.Auth)
		s.neo4jProtocolChoice = neo4jProtocolCaption(s.connectionDraft.Neo4jOptions.Protocol)
		s.neo4jTLSChoice = neo4jTLSCaption(s.connectionDraft.TLSMode)
	}
	if s.connectionDraft.Kind == connections.VictoriaMetrics {
		s.victoriaMetricsAuthChoice = victoriaMetricsAuthCaption(s.connectionDraft.VictoriaMetricsOptions.Auth)
	}
	if s.connectionDraft.Kind == connections.InfluxDB {
		s.initializeInfluxDBInputs()
	}
	if s.connectionDraft.Kind == connections.InfluxDB3 {
		s.influxDB3AuthChoice = influxDB3AuthCaption(s.connectionDraft.InfluxDB3Options.Auth)
	}
	if s.connectionDraft.Kind == connections.Milvus {
		s.milvusAuthChoice = milvusAuthCaption(s.connectionDraft.MilvusOptions.Auth)
	}
	if s.connectionDraft.Kind == connections.Weaviate {
		s.weaviateAuthChoice = weaviateAuthCaption(s.connectionDraft.WeaviateOptions.Auth)
	}
	if s.connectionDraft.Kind == connections.ChromaDB {
		s.chromaAuthChoice = chromaAuthCaption(s.connectionDraft.ChromaOptions.Auth)
	}
	if s.connectionDraft.Kind == connections.Qdrant {
		s.qdrantAuthChoice = qdrantAuthCaption(s.connectionDraft.QdrantOptions.Auth)
	}
	if s.connectionDraft.Kind == connections.Meilisearch {
		s.meilisearchAuthChoice = meilisearchAuthCaption(s.connectionDraft.MeilisearchOptions.Auth)
	}
	if s.connectionDraft.Kind == connections.CouchDB {
		s.couchdbAuthChoice = couchdbAuthCaption(s.connectionDraft.CouchDBOptions.Auth)
	}
	if s.connectionDraft.Kind == connections.Cassandra {
		s.cassandraAuthChoice = cassandraAuthCaption(s.connectionDraft.CassandraOptions.Auth)
	}
	if s.connectionDraft.Kind == connections.Solr {
		s.solrAuthChoice = solrAuthCaption(s.connectionDraft.SolrOptions.Auth)
	}
	if s.connectionDraft.Kind == connections.Easysearch {
		s.easysearchAuthChoice = easysearchAuthCaption(s.connectionDraft.EasysearchOptions.Auth)
	}
	if s.connectionDraft.Kind == connections.Elasticsearch {
		s.elasticsearchAuthChoice = elasticsearchAuthCaption(s.connectionDraft.ElasticsearchOptions.Auth)
	}
	s.initEngineOptionsInputs()
	if s.connectionDraft.Kind.IsMySQLFamily() {
		s.initMySQLAdvancedInputs()
		s.initMySQLSSHInputs()
		s.initMySQLHTTPInputs()
	}
	s.connectionPort = strconv.Itoa(int(s.connectionDraft.Port))
	if s.connectionDraft.Kind == connections.SQLite {
		s.connectionPort = ""
	}
	if s.connectionDraft.Kind == connections.DynamoDB && s.connectionDraft.Port == 0 {
		s.connectionPort = "443"
	}
}

// Close discards configuration drafts and secrets and invalidates async work.
// The non-secret profile remains readable until the next Open call.
func (s *State) Close() {
	s.cancelDriverWork()
	s.driverWork.packages = nil
	s.driverWork.message = ""
	s.h2Numbers = [6]string{}
	s.trinoNumbers = [6]string{}
	s.trinoModeChoice, s.trinoDriverChoice = "", ""
	s.h2ModeChoice, s.h2ProfileChoice, s.h2DriverChoice = "", "", ""
	s.h2CustomBase, s.h2CustomClass, s.h2CustomPaths = "", "", nil
	s.etcdAuthChoice, s.etcdPrefixChoice, s.etcdTLSChoice = "", "", ""
	s.neo4jAuthChoice, s.neo4jProtocolChoice, s.neo4jTLSChoice = "", "", ""
	s.victoriaMetricsAuthChoice = ""
	s.influxDB3AuthChoice = ""
	s.influxDBVersionChoice, s.influxDBLanguageChoice, s.influxDBAuthChoice = "", "", ""
	s.milvusAuthChoice = ""
	s.weaviateAuthChoice = ""
	s.chromaAuthChoice = ""
	s.qdrantAuthChoice = ""
	s.meilisearchAuthChoice = ""
	s.couchdbAuthChoice = ""
	s.cassandraAuthChoice = ""
	s.solrAuthChoice = ""
	s.easysearchAuthChoice = ""
	s.elasticsearchAuthChoice = ""
	s.engineFileVersion++
	s.uriOpen = false
	s.uriReturn, s.uriConfirm = false, false
	s.uriGroup = ""
	s.uriText = ""
	s.uriError = ""
	s.initialSQLRequest++
	s.initialSQLResults = nil

	s.cancelMySQLConnectionTest()
	s.resetConnectionConfigurations()
	s.active = false
	s.connectionSecret = ""
	s.dynamodbSessionToken = ""
	s.prestosqlSecrets = [4]string{}
	s.prestosqlRemoveOpen = false
	s.prestosqlRemoveOriginal = nil
	s.redisSentinelPassword = ""
	s.redisSaveSentinelPassword = false
	s.redisHadSentinelPassword = false
	s.clearMySQLSSLPassphrase()
	s.clearMySQLSSHSecrets()
	s.clearMySQLHTTPSecrets()
	s.mysqlSaveTunnelSecrets = false
	s.tunnelSecretsLoadFailed = false
	s.clearMySQLInitialQuery()
	s.connectionError = ""
	s.validationField = ""
	s.validationErrorField = ""
}

func (s *State) Cancel() {
	s.Close()
	if s.canceled != nil {
		s.canceled()
	}
}

func (s *State) Back() {
	if s.connectionDraft.Kind == connections.PrestoSQL {
		s.resetConnectionConfigurations()
	}
	s.cancelDriverWork()
	s.driverWork.packages = nil
	s.engineFileVersion++
	s.cancelMySQLConnectionTest()
	s.active = false
	s.connectionEditorTab = 0
	s.connectionSecret = ""
	s.dynamodbSessionToken = ""
	s.prestosqlSecrets = [4]string{}
	s.prestosqlRemoveOpen = false
	s.prestosqlRemoveOriginal = nil
	s.connectionSavePassword = false
	s.redisSentinelPassword = ""
	s.redisSaveSentinelPassword = false
	s.redisHadSentinelPassword = false
	s.clearMySQLSSLPassphrase()
	s.clearMySQLSSHSecrets()
	s.clearMySQLHTTPSecrets()
	s.mysqlSaveTunnelSecrets = false
	s.tunnelSecretsLoadFailed = false
	s.clearMySQLInitialQuery()
	s.connectionError = ""
	if s.back != nil {
		s.back()
	}
}

func (s *State) Title() string {
	prefix := "新建连接"
	if s.connectionDraft.ID != 0 {
		prefix = "编辑连接"
	}
	if s.active && s.connectionDraft.Kind != "" {
		if s.connectionDraft.ID != 0 && s.connectionDraft.Kind.IsMySQLFamily() {
			return s.connectionMainConfig.profile.Name + " - " + locales.Text("编辑连接") + " (" + connectionKindName(s.connectionDraft.Kind) + ")"
		}
		return locales.Text(prefix) + " (" + connectionKindName(s.connectionDraft.Kind) + ")"
	}
	return locales.Text(prefix)
}

func connectionKindName(kind connections.Kind) string {
	if descriptor, ok := connections.Describe(kind); ok {
		return descriptor.Label
	}
	return "未知类型"
}
