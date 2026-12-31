package shell

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/queryplan"
	"github.com/nyakang/nyadb/internal/db/rediscommand"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	mysqlsvc "github.com/nyakang/nyadb/internal/services/mysql"
	"github.com/nyakang/nyadb/internal/ui/sessionbrowser"
	"github.com/nyakang/nyadb/internal/ui/sqlworkspace"
	"github.com/nyakang/nyadb/locales"
	"io"
	"strings"
)

func (s *State) initRuntime() {
	s.mysqlTemplate = mysqlsvc.NewMySQLSessionManager()
	s.runtime = dbruntime.New()
	dbruntime.RegisterBuiltins(s.runtime, s.mysqlTemplate)
	s.sessions.SetEngineRuntime(sessionbrowser.EngineRuntime{Open: s.runtime.ConnectSession, Connect: s.runtime.Connect, Session: s.runtime.Session, Disconnect: s.runtime.Disconnect, Close: s.runtime.Close, IsConnected: s.runtime.IsConnected})
}

func (s *State) sqlRuntime() sqlworkspace.Runtime {
	return sqlworkspace.EngineRuntime(s.runtime.Session)
}
func (s *State) SetEngineFiles(pick func(string) (string, error), write func(string, func(io.Writer) error) error) {
	s.dataWorkspace.SetFiles(pick, write)
	s.objectWorkspace.SetSchemaReceiptFiles(pick, write)
}
func (s *State) engineSessionToolbar(c *ui.Context) bool {
	p, ok := s.currentProfile()
	if !ok || p.Kind.IsMySQLFamily() {
		return false
	}
	status := s.sessions.StatusFor(p.ID)
	ui.Column(c).Gap(5).Children(func() {
		if p.Kind == connections.DynamoDB && status != "已连接" && status != "连接中" {
			w := s.sessions.Current()
			ui.TextInput(c, &w.Password).Password().Label(locales.Text("本次 DynamoDB 访问密钥")).Placeholder("Secret Access Key")
			ui.TextInput(c, &w.DynamoDBToken).Password().Label(locales.Text("本次 DynamoDB 会话令牌（可选）")).Placeholder(locales.Text("本次 DynamoDB 会话令牌（可选）"))
		}
		if p.Kind == connections.PrestoSQL && status != "已连接" {
			draft := &s.sessions.Current().PrestoSQLCredentials
			ui.TextInput(c, &draft.Password).Password().Label(locales.Text("PrestoSQL 会话密码"))
			if p.TLSMode != "disable" {
				if p.PrestoSQLOptions.TrustStorePath != "" {
					ui.TextInput(c, &draft.TrustStorePassword).Password().Label(locales.Text("PrestoSQL 会话信任库密码"))
				}
				if p.PrestoSQLOptions.KeyStorePath != "" {
					ui.TextInput(c, &draft.KeyStorePassword).Password().Label(locales.Text("PrestoSQL 会话密钥库密码"))
				}
				ui.TextInput(c, &draft.AccessToken).Password().Label(locales.Text("PrestoSQL 会话访问令牌"))
			}
			ui.TextInput(c, &draft.ExtraCredentials).Password().Label(locales.Text("PrestoSQL 会话附加凭据"))
		}
		if (p.Kind == connections.InfluxDB && p.InfluxDBOptions.Auth != "none" || p.Kind == connections.InfluxDB3 && p.InfluxDB3Options.Auth == "token" || p.Kind == connections.VictoriaMetrics && p.VictoriaMetricsOptions.Auth == "basic" || p.Kind == connections.Access || p.Kind == connections.Dremio || p.Kind == connections.IRIS || p.Kind == connections.Xugu || p.Kind == connections.YashanDB || p.Kind == connections.Kylin || p.Kind == connections.DB2 || p.Kind == connections.Firebird || p.Kind == connections.Databend && p.DatabendOptions.Auth != "none" || p.Kind == connections.ZooKeeper && p.ZooKeeperOptions.Auth != "none" || p.Kind == connections.ManticoreSearch || p.Kind == connections.TDengine || p.Kind == connections.IoTDB || p.Kind == connections.HBase || p.Kind == connections.Turso || p.Kind == connections.QuestDB || p.Kind == connections.RQLite && p.RQLiteOptions.Auth == "basic" || p.Kind == connections.H2 || p.Kind.IsIgnite() || p.Kind.IsHiveServer2() || p.Kind == connections.Exasol || p.Kind == connections.NebulaGraph || p.Kind.IsPostgreSQLFamily() || p.Kind == connections.ClickHouse || p.Kind == connections.Doris || p.Kind == connections.SelectDB || p.Kind == connections.StarRocks || p.Kind == connections.Trino || p.Kind == connections.SQLServer || p.Kind == connections.Oracle || p.Kind == connections.Dameng || p.Kind.IsREST() || p.Kind == connections.MongoDB || p.Kind == connections.Redis || p.Kind == connections.Neo4j && p.Neo4jOptions.Auth == "basic" || p.Kind == connections.Cassandra && p.CassandraOptions.Auth == "password" || p.Kind == connections.Etcd && p.EtcdOptions.Auth == "basic" || p.Kind == connections.Consul && p.ConsulOptions.Auth == "token") && p.Kind != connections.Impala && status != "已连接" && !(p.Kind == connections.Solr && p.SolrOptions.Auth == "none") && !(p.Kind == connections.CouchDB && p.CouchDBOptions.Auth == "none") && !(p.Kind == connections.Meilisearch && p.MeilisearchOptions.Auth == "none") && !(p.Kind == connections.Qdrant && p.QdrantOptions.Auth == "none") && !(p.Kind == connections.Milvus && p.MilvusOptions.Auth == "none") && !(p.Kind == connections.Weaviate && p.WeaviateOptions.Auth == "none") && !(p.Kind == connections.ChromaDB && p.ChromaOptions.Auth == "none") {
			label := locales.Text("PostgreSQL 会话密码")
			if p.Kind == connections.ManticoreSearch {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "Manticore Search")
			}
			if p.Kind == connections.Access {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "Microsoft Access")
			}
			if p.Kind == connections.DB2 {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "IBM Db2")
			}
			if p.Kind == connections.Dremio {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "Dremio")
			}
			if p.Kind == connections.Xugu || p.Kind == connections.YashanDB {
				d, _ := connections.Describe(p.Kind)
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), d.Label)
			}
			if p.Kind == connections.Kylin {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "Apache Kylin")
			}
			if p.Kind == connections.IRIS {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "InterSystems IRIS")
			}
			if p.Kind == connections.Firebird {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "Firebird")
			}
			if p.Kind == connections.Databend {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "Databend")
				if p.DatabendOptions.Auth == "bearer" {
					label = locales.Text("本次 Databend 会话令牌")
				}
			}
			if p.Kind == connections.ZooKeeper {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "ZooKeeper")
			}
			if p.Kind == connections.TDengine {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "TDengine")
			}
			if p.Kind == connections.IoTDB {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "Apache IoTDB")
			}
			if p.Kind == connections.HBase {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "Apache HBase")
			}
			if p.Kind == connections.QuestDB {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "QuestDB")
			}
			if p.Kind == connections.Cloudberry || p.Kind == connections.OpenTenBase {
				descriptor, _ := connections.Describe(p.Kind)
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), descriptor.Label)
			}
			if p.Kind == connections.RQLite {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "RQLite")
			}
			if p.Kind == connections.Turso {
				label = fmt.Sprintf(locales.Text("本次 %s 会话令牌"), "Turso")
			}
			if p.Kind == connections.H2 {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "H2")
			}
			if p.Kind.IsIgnite() || p.Kind == connections.Exasol || p.Kind == connections.NebulaGraph || p.Kind.IsHiveServer2() {
				product, _ := connections.Describe(p.Kind)
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), product.Label)
			}
			if p.Kind == connections.Consul {
				label = locales.Text("本次 Consul 会话 token")
			}
			if p.Kind == connections.Etcd {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "etcd")
			}
			if p.Kind == connections.Neo4j {
				label = locales.Text("Neo4j 会话密码")
			}
			if p.Kind == connections.Cassandra {
				label = locales.Text("Cassandra 会话密码")
			}
			if p.Kind == connections.CockroachDB {
				label = locales.Text("CockroachDB 会话密码")
			}
			if p.Kind == connections.KWDB {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "KWDB")
			}
			if p.Kind.IsGaussFamily() {
				label = locales.Text("openGauss 会话密码")
				if p.Kind == connections.GaussDB {
					label = locales.Text("GaussDB 会话密码")
				}
			}
			if p.Kind == connections.Kingbase {
				label = locales.Text("KingbaseES 会话密码")
			}
			if p.Kind == connections.Redis {
				label = locales.Text("Redis 会话密码")
			}
			if p.Kind.IsREST() {
				label = locales.Text("Elasticsearch 会话凭据")
				if p.Kind == connections.Easysearch {
					label = locales.Text("Easysearch 会话凭据")
				}
				if p.Kind == connections.Solr {
					label = locales.Text("Solr 会话凭据")
				}
			}
			if p.Kind == connections.VictoriaMetrics {
				label = fmt.Sprintf(locales.Text("本次 %s 会话密码"), "VictoriaMetrics")
			}
			if p.Kind == connections.InfluxDB {
				label = locales.Text("InfluxDB 会话密码")
				if p.InfluxDBOptions.Auth == "token" {
					label = locales.Text("InfluxDB 会话 Token")
				}
			}
			if p.Kind == connections.InfluxDB3 {
				label = locales.Text("InfluxDB3 会话 Token")
			}
			if p.Kind == connections.Milvus {
				label = locales.Text("Milvus 会话密码")
			}
			if p.Kind == connections.Weaviate {
				label = locales.Text("Weaviate 会话 Token")
			}
			if p.Kind == connections.ChromaDB {
				label = locales.Text("ChromaDB 会话 Token")
			}
			if p.Kind == connections.Qdrant {
				label = locales.Text("Qdrant 会话 API key")
			}
			if p.Kind == connections.Meilisearch {
				label = locales.Text("Meilisearch 会话 API key")
			}
			if p.Kind == connections.CouchDB {
				label = locales.Text("CouchDB 会话密码")
			}
			if p.Kind == connections.MongoDB {
				label = locales.Text("MongoDB 会话密码")
			}
			if p.Kind == connections.Dameng {
				label = locales.Text("达梦会话密码")
			}
			if p.Kind == connections.Oracle {
				label = locales.Text("Oracle 会话密码")
			}
			if p.Kind == connections.SQLServer {
				label = locales.Text("SQL Server 会话密码")
			}
			if p.Kind == connections.Doris {
				label = locales.Text("Doris 会话密码")
			}
			if p.Kind == connections.SelectDB {
				label = locales.Text("SelectDB 会话密码")
			}
			if p.Kind == connections.Trino {
				label = locales.Text("Trino 会话密码")
			}
			if p.Kind == connections.StarRocks {
				label = locales.Text("StarRocks 会话密码")
			}
			if p.Kind == connections.ClickHouse {
				label = locales.Text("ClickHouse 会话密码")
			}
			ui.TextInput(c, &s.sessions.Current().Password).Password().Label(label)
			if p.Kind == connections.Redis && p.RedisOptions.Topology == "sentinel" {
				ui.TextInput(c, &s.sessions.Current().SentinelPassword).Password().Label(locales.Text("Sentinel 会话密码"))
			}
		}
		ui.Row(c).Gap(5).Children(func() {
			if status == "连接中" || status == "已连接" {
				if ui.Button(c, locales.Text("断开连接")).Clicked() {
					s.disconnectMySQLProfile(p.ID)
				}
			} else {
				if ui.Button(c, locales.Text("连接")).Label(locales.Text("连接所选数据库")).Clicked() {
					if !s.guardMySQLSessionChange(p.ID, func(next ui.Services) { s.sessions.Connect(p, next.Invalidate) }) {
						s.sessions.Connect(p, c.Services().Invalidate)
					}
				}
			}
		})
		if w := s.sessions.Workspace(p.ID); w != nil && w.Error != "" {
			ui.Text(c, w.Error)
		}
	})
	return true
}

func (s *State) objectCapabilitiesFor(id int64) contract.Capabilities {
	session, e := s.runtime.Session(id)
	if e != nil {
		return contract.Capabilities{}
	}
	return session.Capabilities()
}
func (s *State) sqlStatementAtCaret(id int64, source string, cursor int) string {
	for _, p := range s.navigation.Profiles() {
		if p.ID == id && p.Kind == connections.Firebird {
			return sqltext.FirebirdStatementAt(source, cursor)
		}
		if p.ID == id && p.Kind == connections.Databend {
			return sqltext.DatabendStatementAt(source, cursor)
		}
		if p.ID == id && p.Kind == connections.Cassandra {
			return sqltext.CassandraStatementAt(source, cursor)
		}
		if p.ID == id && p.Kind == connections.Redis {
			return rediscommand.StatementAt(source, cursor)
		}
		if p.ID == id && (p.Kind == connections.DynamoDB || p.Kind == connections.Neo4j || p.Kind == connections.NebulaGraph || p.Kind == connections.MongoDB || p.Kind.IsREST()) {
			return strings.TrimSpace(source)
		}
		if p.ID == id && p.Kind == connections.Dameng {
			return sqltext.DamengStatementAt(source, cursor)
		}
		if p.ID == id && p.Kind == connections.Oracle {
			return sqltext.OracleStatementAt(source, cursor)
		}
		if p.ID == id && p.Kind.IsGaussFamily() {
			return sqltext.OpenGaussStatementAt(source, cursor)
		}
		if p.ID == id && p.Kind == connections.DuckDB {
			return sqltext.DuckDBStatementAt(source, cursor)
		}
		if p.ID == id && p.Kind == connections.SQLServer {
			return sqltext.SQLServerStatementAt(source, cursor)
		}
		if p.ID == id && (p.Kind == connections.Trino || p.Kind == connections.PrestoSQL) {
			return sqltext.TrinoStatementAt(source, cursor)
		}
		if p.ID == id && (p.Kind == connections.ClickHouse || p.Kind == connections.TDengine) {
			return sqltext.ClickHouseStatementAt(source, cursor)
		}
		if p.ID == id && !p.Kind.IsMySQLFamily() && p.Kind != connections.ClickHouse && p.Kind != connections.Doris && p.Kind != connections.SelectDB && p.Kind != connections.StarRocks {
			return sqltext.PortableStatementAt(source, cursor)
		}
	}
	return ""
}

func (s *State) sqlFormat(id int64, source string) (string, error) {
	for _, p := range s.navigation.Profiles() {
		if p.ID == id && p.Kind == connections.Databend {
			return sqltext.FormatDatabend(source)
		}
		if p.ID == id && (p.Kind == connections.DynamoDB || p.Kind == connections.InfluxDB || p.Kind == connections.InfluxDB3 || p.Kind == connections.VictoriaMetrics || p.Kind == connections.Access || p.Kind == connections.Phoenix || p.Kind == connections.Dremio || p.Kind == connections.IRIS || p.Kind == connections.Xugu || p.Kind == connections.YashanDB || p.Kind == connections.Kylin || p.Kind == connections.DB2 || p.Kind == connections.Firebird || p.Kind == connections.IoTDB || p.Kind == connections.HBase || p.Kind == connections.Turso || p.Kind == connections.Neo4j || p.Kind == connections.NebulaGraph || p.Kind == connections.Cassandra || p.Kind == connections.KWDB) {
			return "", contract.ErrUnsupported
		}
	}
	for _, p := range s.navigation.Profiles() {
		if p.ID == id && p.Kind.IsREST() {
			return source, nil
		}
		if p.ID == id && p.Kind == connections.Redis {
			return rediscommand.Format(source)
		}
	}
	for _, p := range s.navigation.Profiles() {
		if p.ID == id && p.Kind == connections.MongoDB {
			var out bytes.Buffer
			err := json.Indent(&out, []byte(source), "", "  ")
			return out.String(), err
		}
		if p.ID == id && p.Kind == connections.Dameng {
			return sqltext.FormatDameng(source)
		}
		if p.ID == id && p.Kind == connections.Oracle {
			return sqltext.FormatOracle(source)
		}
		if p.ID == id && p.Kind.IsGaussFamily() {
			return sqltext.FormatOpenGauss(source)
		}
		if p.ID == id && p.Kind == connections.DuckDB {
			return sqltext.FormatDuckDB(source)
		}
		if p.ID == id && p.Kind == connections.SQLServer {
			return sqltext.FormatSQLServer(source)
		}
		if p.ID == id && (p.Kind == connections.Trino || p.Kind == connections.PrestoSQL) {
			return sqltext.FormatTrino(source)
		}
		if p.ID == id && (p.Kind == connections.ClickHouse || p.Kind == connections.TDengine) {
			return sqltext.FormatClickHouse(source)
		}
		if p.ID == id && !p.Kind.IsMySQLFamily() && p.Kind != connections.ClickHouse && p.Kind != connections.Doris && p.Kind != connections.SelectDB && p.Kind != connections.StarRocks {
			return sqltext.FormatPortable(source)
		}
	}
	return sqltext.Format(source)
}

func (s *State) sqlValidateExplain(id int64, source string) error {
	for _, p := range s.navigation.Profiles() {
		if p.ID == id && (p.Kind == connections.DynamoDB || p.Kind == connections.InfluxDB || p.Kind == connections.InfluxDB3 || p.Kind == connections.VictoriaMetrics || p.Kind == connections.Access || p.Kind == connections.Phoenix || p.Kind == connections.Dremio || p.Kind == connections.IRIS || p.Kind == connections.Xugu || p.Kind == connections.YashanDB || p.Kind == connections.Kylin || p.Kind == connections.DB2 || p.Kind == connections.Firebird || p.Kind == connections.IoTDB || p.Kind == connections.HBase || p.Kind == connections.Turso || p.Kind == connections.Neo4j || p.Kind == connections.NebulaGraph || p.Kind == connections.Cassandra) {
			return contract.ErrUnsupported
		}
	}
	for _, p := range s.navigation.Profiles() {
		if p.ID == id && (p.Kind == connections.Trino || p.Kind == connections.PrestoSQL) {
			return sqltext.SingleTrinoStatement(source)
		}
		if p.ID == id && p.Kind == connections.Oracle {
			return sqltext.SingleOracleStatement(source)
		}
		if p.ID == id && p.Kind == connections.DuckDB {
			return sqltext.SingleDuckDBStatement(source)
		}
		if p.ID == id && p.Kind == connections.SQLServer {
			return sqltext.SingleSQLServerStatement(source)
		}
	}
	for _, p := range s.navigation.Profiles() {
		if p.ID == id && (p.Kind == connections.ClickHouse || p.Kind == connections.TDengine) {
			return sqltext.SingleClickHouseStatement(source)
		}
		if p.ID == id && !p.Kind.IsMySQLFamily() && p.Kind != connections.ClickHouse && p.Kind != connections.Doris && p.Kind != connections.SelectDB && p.Kind != connections.StarRocks {
			return sqltext.SinglePortableStatement(source)
		}
	}
	return sqltext.SingleMySQLStatement(source)
}

func (s *State) sqlPlanEngine(id int64) string {
	for _, p := range s.navigation.Profiles() {
		if p.ID == id {
			if p.Kind == connections.InfluxDB {
				return p.InfluxDBOptions.Language
			}
			return string(p.Kind)
		}
	}
	return "mysql"
}
func (s *State) sqlBuildExplain(id int64, text string) (string, error) {
	engine := s.sqlPlanEngine(id)
	if engine == "cassandra" || engine == "dynamodb" || engine == "kwdb" {
		return "", contract.ErrUnsupported
	}
	return queryplan.Build(engine, text)
}
func (s *State) sqlParsePlan(id int64, result contract.SQLResult) (*contract.ExecutionPlan, error) {
	return queryplan.Parse(s.sqlPlanEngine(id), result)
}

func (s *State) sqlPlanParser(id int64) func(contract.SQLResult) (*contract.ExecutionPlan, error) {
	engine := s.sqlPlanEngine(id)
	return func(result contract.SQLResult) (*contract.ExecutionPlan, error) {
		return queryplan.Parse(engine, result)
	}
}
