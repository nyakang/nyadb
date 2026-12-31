package connections

import (
	"errors"
	"net"
	"net/url"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// URIImport contains a temporary secret, never part of Profile or storage.
// Errors and formatted values deliberately do not contain the original URI.
type URIImport struct {
	PrestoSQLCredentials PrestoSQLCredentials `json:"-"`
	Profile              Profile
	Password             string `json:"-"`
}

func (URIImport) String() string   { return "connection URI import (credentials redacted)" }
func (URIImport) GoString() string { return "connection URI import (credentials redacted)" }

var ErrURI = errors.New("invalid or unsupported connection URI")
var ErrURIOptions = errors.New("unsupported connection URI options")

// ParseURI accepts only settings the current engines actually execute. It
// never opens a file or network connection, and never returns url.Parse's
// userinfo-bearing errors to a caller.
func ParseURI(raw string) (URIImport, error) {
	fail := func(err error) (URIImport, error) { return URIImport{}, err }
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 16<<10 || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return fail(ErrURI)
	}
	if strings.HasPrefix(strings.ToLower(raw), "jdbc:h2:") {
		return parseH2URI(raw)
	}
	if strings.HasPrefix(strings.ToLower(raw), "zookeeper://") {
		return ParseZooKeeperURI("zookeeper://" + raw[len("zookeeper://"):])
	}
	for _, prefix := range []string{"jdbc:taos-ws://", "jdbc:taos-rs://"} {
		if strings.HasPrefix(strings.ToLower(raw), prefix) {
			raw = "tdengine://" + raw[len(prefix):]
			break
		}
	}
	if scheme, _, ok := strings.Cut(raw, ":"); ok && strings.EqualFold(scheme, "gaussdb") {
		return parseRawGaussDBURI(raw)
	}
	if strings.HasPrefix(strings.ToLower(raw), "jdbc:firebirdsql://") {
		raw = "firebird://" + raw[len("jdbc:firebirdsql://"):]
	}
	if strings.HasPrefix(strings.ToLower(raw), "jdbc:ucanaccess://") {
		raw = "access://" + raw[len("jdbc:ucanaccess://"):]
	}
	if strings.HasPrefix(strings.ToLower(raw), "jdbc:db2://") {
		raw = raw[len("jdbc:"):]
	}
	if strings.HasPrefix(strings.ToLower(raw), "jdbc:phoenix:") {
		return parsePhoenixURI(raw[len("jdbc:phoenix:"):])
	}
	if strings.HasPrefix(strings.ToLower(raw), "jdbc:dremio:direct=") {
		raw = "dremio://" + raw[len("jdbc:dremio:direct="):]
	}
	if strings.HasPrefix(strings.ToLower(raw), "jdbc:arrow-flight-sql://") {
		raw = "arrow-flight-sql://" + raw[len("jdbc:arrow-flight-sql://"):]
	}
	for _, scheme := range []string{"xugu", "oscar", "yasdb", "iris", "kylin", "highgo", "uxdb", "cache", "vertica", "gbase", "gbase8a", "gbase8s", "gbasedbt-sqli", "gbase8c", "vastbase"} {
		if strings.HasPrefix(strings.ToLower(raw), "jdbc:"+scheme+"://") {
			raw = raw[len("jdbc:"):]
			break
		}
	}
	jdbcDatabend := strings.HasPrefix(strings.ToLower(raw), "jdbc:databend://")
	if jdbcDatabend {
		raw = raw[len("jdbc:"):]
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Fragment != "" || u.RawFragment != "" || strings.ContainsRune(raw, '#') {
		return fail(ErrURI)
	}
	var kind Kind
	switch strings.ToLower(u.Scheme) {
	case "manticoresearch":
		return parseManticoreURI(u)
	case "prestosql":
		return ParsePrestoSQLURI(raw)
	case "access":
		return parseAccessURI(u)
	case "db2":
		return parseDB2URI(u)
	case "dremio", "arrow-flight-sql":
		return parseDremioURI(u)
	case "iris":
		return parseJDBCServerURI(u, IRIS)
	case "vastbase":
		return parseJDBCServerURI(u, Vastbase)
	case "cache":
		return parseJDBCServerURI(u, Cache)
	case "uxdb":
		return parseJDBCServerURI(u, UXDB)
	case "vertica":
		return parseJDBCServerURI(u, Vertica)
	case "highgo":
		return parseJDBCServerURI(u, HighGo)
	case "gbase", "gbase8a":
		return parseJDBCServerURI(u, GBase8a)
	case "gbasedbt-sqli", "gbase8s":
		if db, opts, ok := strings.Cut(u.Path, ":"); ok {
			if !strings.EqualFold(opts, "GBASEDBTSERVER=gbase8s") {
				return fail(ErrURIOptions)
			}
			u.Path = db
		}
		return parseJDBCServerURI(u, GBase8s)
	case "gbase8c":
		return parseJDBCServerURI(u, GBase8c)
	case "oscar":
		return parseJDBCServerURI(u, Oscar)
	case "xugu":
		return parseJDBCServerURI(u, Xugu)
	case "yasdb", "yashandb":
		return parseJDBCServerURI(u, YashanDB)
	case "kylin":
		return parseJDBCServerURI(u, Kylin)
	case "firebird":
		return parseFirebirdURI(u)
	case "databend":
		return parseDatabendURI(u, jdbcDatabend)
	case "tdengine", "taosws", "taoswss", "ws", "wss":
		return parseTDengineURI(u)
	case "hbase":
		return parseHBaseURI(u)
	case "iotdb":
		return parseIoTDBURI(u)
	case "questdb":
		return parseQuestDBURI(u)
	case "rqlite", "rqlites":
		return ParseRQLiteURI(raw)
	case "turso":
		return parseTursoURI(u)
	case "consul", "consuls":
		return ParseConsulURI(raw)
	case "etcd", "etcds":
		return ParseEtcdURI(raw)
	case "bolt", "bolt+s", "bolt+ssc", "neo4j", "neo4j+s", "neo4j+ssc":
		return ParseNeo4jURI(raw)
	case "victoriametrics", "victoriametricss":
		return ParseVictoriaMetricsURI(raw)
	case "influxdb":
		return ParseInfluxDBURI(raw)
	case "influxdb3":
		return ParseInfluxDB3URI(raw)
	case "milvus":
		return ParseMilvusURI(raw)
	case "weaviate":
		return ParseWeaviateURI(raw)
	case "chromadb":
		return ParseChromaURI(raw)
	case "qdrant":
		return ParseQdrantURI(raw)
	case "meilisearch":
		return ParseMeilisearchURI(raw)
	case "couchdb":
		return ParseCouchDBURI(raw)
	case "cassandra":
		return ParseCassandraURI(raw)
	case "solr":
		return parseSolrURI(u)
	case "easysearch":
		return parseEasysearchURI(u)
	case "elasticsearch":
		return parseElasticsearchURI(u)
	case "trino":
		return parseTrinoURI(u)
	case "dameng", "dm":
		return parseDamengURI(u)
	case "redis", "rediss":
		return parseRedisURI(u)
	case "mongodb", "mongodb+srv":
		return parseMongoDBURI(u)
	case "dynamodb", "dynamodbs":
		return ParseDynamoDBURI(raw, Profile{})
	case "mqtt", "mqtts":
		kind = MQTT
		if strings.EqualFold(u.Scheme, "mqtts") {
			// mqtts is an explicit TLS transport. Query options remain reserved.
			// The generic URI path below preserves userinfo only in URIImport.Password.
		}
	case "nacos", "nacoss":
		kind = Nacos
	case "amqp", "amqps":
		kind = RabbitMQ
	case "kafka", "kafkas":
		kind = Kafka
	case "rocketmq", "rocketmqs":
		kind = RocketMQ
	case "pulsar", "pulsars":
		kind = Pulsar
	case "oracle":
		kind = Oracle
	case "duckdb":
		kind = DuckDB
	case "sqlserver", "mssql":
		kind = SQLServer
	case "ignite", "ignitev2":
		kind = Ignite
	case "ignite3", "ignitev3":
		kind = Ignite3
	case "hive", "hives":
		kind = Hive
	case "impala", "impalas":
		kind = Impala
	case "kyuubi", "kyuubis":
		kind = Kyuubi
	case "spark", "sparks":
		kind = Spark
	case "nebula", "nebulagraph", "nebulas":
		kind = NebulaGraph
	case "exasol", "exa":
		kind = Exasol
	case "mysql":
		kind = MySQL
	case "mariadb":
		kind = MariaDB
	case "oceanbase":
		kind = OceanBase
	case "tidb":
		kind = TiDB
	case "tdsql":
		kind = TDSQL
	case "polardb":
		kind = PolarDB
	case "greatsql":
		kind = GreatSQL
	case "dolt":
		kind = Dolt
	case "cockroachdb", "cockroach":
		kind = CockroachDB
	case "kwdb":
		kind = KWDB
	case "opengauss":
		kind = OpenGauss
	case "kingbase":
		kind = Kingbase
	case "postgres", "postgresql":
		kind = PostgreSQL
	case "cloudberry":
		kind = Cloudberry
	case "opentenbase":
		kind = OpenTenBase
	case "clickhouse":
		kind = ClickHouse
	case "doris":
		kind = Doris
	case "selectdb":
		kind = SelectDB
	case "starrocks":
		kind = StarRocks
	case "sqlite", "file":
		kind = SQLite
	default:
		return fail(ErrURI)
	}
	p, err := Defaults(kind)
	if err != nil {
		return fail(ErrURI)
	}
	options, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return fail(ErrURI)
	}
	if kind == DuckDB {
		if u.User != nil || u.Host != "" && u.Host != "localhost" || !strings.HasPrefix(u.Path, "/") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
			return fail(ErrURIOptions)
		}
		for key, values := range options {
			if key != "read_only" || len(values) != 1 || values[0] != "true" && values[0] != "false" {
				return fail(ErrURIOptions)
			}
			p.DuckDBOptions.ReadOnly = values[0] == "true"
		}
		path := u.Path
		if path == "/:memory:" {
			p.Database = ":memory:"
		} else {
			if runtime.GOOS == "windows" && len(path) >= 4 && path[2] == ':' && path[3] == '/' {
				path = path[1:]
			}
			p.Database = filepath.Clean(filepath.FromSlash(path))
			if !filepath.IsAbs(p.Database) {
				return fail(ErrURI)
			}
		}
		p.Name = "DuckDB · " + filepath.Base(p.Database)
		p, err = NormalizeProfile(p)
		if err != nil {
			return fail(ErrURI)
		}
		return URIImport{Profile: p}, nil
	}
	if kind == SQLite {
		if u.User != nil || u.Host != "" && u.Host != "localhost" || len(options) > 0 || !strings.HasPrefix(u.Path, "/") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
			return fail(ErrURIOptions)
		}
		path := u.Path
		if runtime.GOOS == "windows" && len(path) >= 4 && path[0] == '/' && path[2] == ':' && path[3] == '/' {
			path = path[1:]
		}
		p.Database = filepath.Clean(filepath.FromSlash(path))
		if !filepath.IsAbs(p.Database) {
			return fail(ErrURI)
		}
		p.Name = "SQLite · " + filepath.Base(p.Database)
		p, err = NormalizeProfile(p)
		if err != nil {
			return fail(ErrURI)
		}
		return URIImport{Profile: p}, nil
	}
	host := u.Hostname()
	if host == "" || strings.ContainsAny(host, "@/?#\\\r\n\x00") || strings.IndexFunc(host, unicode.IsSpace) >= 0 {
		return fail(ErrURI)
	}
	if strings.Contains(host, ":") && net.ParseIP(strings.Split(host, "%")[0]) == nil {
		return fail(ErrURI)
	}
	// Bare IPv6 and dangling colons are ambiguous rather than default ports.
	if strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") || strings.HasSuffix(u.Host, ":") {
		return fail(ErrURI)
	}
	p.Host = host
	if value := u.Port(); value != "" {
		n, e := strconv.ParseUint(value, 10, 16)
		if e != nil || n == 0 {
			return fail(ErrURI)
		}
		p.Port = uint16(n)
	}
	password := ""
	if u.User != nil {
		p.Username = u.User.Username()
		password, _ = u.User.Password()
	}
	path := strings.TrimPrefix(u.EscapedPath(), "/")
	if strings.Contains(path, "/") {
		return fail(ErrURI)
	}
	p.Database, err = url.PathUnescape(path)
	if err != nil {
		return fail(ErrURI)
	}
	if kind == Kyuubi || kind == Impala {
		expectedAuth := "NONE"
		if kind == Impala {
			expectedAuth = "NOSASL"
			if password != "" {
				return fail(ErrURIOptions)
			}
		}
		if p.Database == "" {
			p.Database = "default"
		}
		if auth, ok := options["auth"]; ok {
			if len(auth) != 1 || !strings.EqualFold(auth[0], expectedAuth) {
				return fail(ErrURIOptions)
			}
			delete(options, "auth")
		}
	}
	if kind == Kingbase && (p.Database == "" || u.User == nil || p.Username == "") {
		return fail(ErrURI)
	}
	switch strings.ToLower(u.Scheme) {
	case "impalas", "kyuubis", "nebulas", "hives", "sparks":
		p.TLSMode = "verify-full"
		if modes, ok := options["sslmode"]; ok && (len(modes) != 1 || !strings.EqualFold(modes[0], "verify-full") && !strings.EqualFold(modes[0], "require")) {
			return fail(ErrURIOptions)
		}
	}
	if kind == MQTT {
		if u.Path != "" && u.Path != "/" || len(options) != 0 {
			return fail(ErrURIOptions)
		}
		if strings.EqualFold(u.Scheme, "mqtts") {
			p.TLSMode = "require"
		}
		p.Database = ""
		p.Name = "MQTT · " + p.Host
		p, err = NormalizeProfile(p)
		if err != nil {
			return fail(ErrURI)
		}
		return URIImport{Profile: p, Password: password}, nil
	}
	if kind == Nacos {
		if u.Path != "" && u.Path != "/" {
			p.NacosOptions.ContextPath = strings.TrimSuffix("/"+strings.Trim(path, "/"), "/")
		}
		if strings.EqualFold(u.Scheme, "nacoss") {
			p.TLSMode = "require"
		}
		p.Database = ""
		p.Name = "Nacos · " + p.Host
		p, err = NormalizeProfile(p)
		if err != nil {
			return fail(ErrURI)
		}
		return URIImport{Profile: p, Password: password}, nil
	}
	if kind == RabbitMQ {
		if strings.EqualFold(u.Scheme, "amqps") {
			p.TLSMode = "require"
		}
		if p.Database == "" {
			p.Database = "/"
		}
		opts := DefaultRabbitMQOptions()
		for key, values := range options {
			if key == "sslmode" {
				if len(values) != 1 || values[0] != "disable" && values[0] != "require" && values[0] != "verify-full" {
					return fail(ErrURIOptions)
				}
				p.TLSMode = values[0]
				continue
			}
			if key != "ca_file" && key != "ca_cert_path" && key != "client_cert_file" && key != "client_cert_path" && key != "client_key_file" && key != "client_key_path" && key != "server_name" && key != "insecure_skip_verify" {
				continue
			}
			if len(values) != 1 || values[0] == "" {
				return fail(ErrURIOptions)
			}
			switch key {
			case "ca_file", "ca_cert_path":
				opts.CAFile = values[0]
			case "client_cert_file", "client_cert_path":
				opts.ClientCertFile = values[0]
			case "client_key_file", "client_key_path":
				opts.ClientKeyFile = values[0]
			case "server_name":
				opts.ServerName = values[0]
			case "insecure_skip_verify":
				if values[0] != "true" && values[0] != "false" {
					return fail(ErrURIOptions)
				}
				opts.InsecureSkipVerify = values[0] == "true"
			}
		}
		opts.VHost = p.Database
		p.RabbitMQOptions = opts
		p.Database = ""
		p.Name = "RabbitMQ · " + p.Host
		p, err = NormalizeProfile(p)
		if err != nil {
			return fail(ErrURI)
		}
		return URIImport{Profile: p, Password: password}, nil
	}
	if kind == Kafka {
		if strings.EqualFold(u.Scheme, "kafkas") {
			p.TLSMode = "require"
		}
		opts := DefaultKafkaOptions()
		for key, values := range options {
			if key == "sasl_mechanism" {
				if len(values) != 1 || values[0] != "none" && values[0] != "plain" && values[0] != "scram-sha-256" && values[0] != "scram-sha-512" {
					return fail(ErrURIOptions)
				}
				opts.SASLMechanism = values[0]
				continue
			}
			if key == "sslmode" {
				if len(values) != 1 || values[0] != "disable" && values[0] != "require" && values[0] != "verify-full" {
					return fail(ErrURIOptions)
				}
				p.TLSMode = values[0]
				continue
			}
			if key != "ca_file" && key != "ca_cert_path" && key != "client_cert_file" && key != "client_cert_path" && key != "client_key_file" && key != "client_key_path" && key != "server_name" && key != "insecure_skip_verify" {
				return fail(ErrURIOptions)
			}
			if len(values) != 1 || values[0] == "" {
				return fail(ErrURIOptions)
			}
			switch key {
			case "ca_file", "ca_cert_path":
				opts.CAFile = values[0]
			case "client_cert_file", "client_cert_path":
				opts.ClientCertFile = values[0]
			case "client_key_file", "client_key_path":
				opts.ClientKeyFile = values[0]
			case "server_name":
				opts.ServerName = values[0]
			case "insecure_skip_verify":
				if values[0] != "true" && values[0] != "false" {
					return fail(ErrURIOptions)
				}
				opts.InsecureSkipVerify = values[0] == "true"
			}
		}
		if p.Database != "" {
			opts.Topic = p.Database
		}
		p.KafkaOptions = opts
		p.Database = ""
		p.Name = "Kafka · " + p.Host
		p, err = NormalizeProfile(p)
		if err != nil {
			return fail(ErrURI)
		}
		return URIImport{Profile: p, Password: password}, nil
	}
	if kind == RocketMQ {
		if strings.EqualFold(u.Scheme, "rocketmqs") {
			p.TLSMode = "require"
		}
		opts := DefaultRocketMQOptions()
		if p.Port != 0 {
			opts.NameServerPort = p.Port
		}
		if p.Database != "" {
			opts.Topic = p.Database
		}
		p.RocketMQOptions = opts
		p.Database = ""
		p.Name = "RocketMQ · " + p.Host
		p, err = NormalizeProfile(p)
		if err != nil {
			return fail(ErrURI)
		}
		return URIImport{Profile: p, Password: password}, nil
	}
	if kind == Pulsar {
		if strings.EqualFold(u.Scheme, "pulsars") {
			p.TLSMode = "require"
		}
		opts := DefaultPulsarOptions()
		for key, values := range options {
			if key == "sslmode" {
				if len(values) != 1 || values[0] != "disable" && values[0] != "require" && values[0] != "verify-full" {
					return fail(ErrURIOptions)
				}
				p.TLSMode = values[0]
				continue
			}
			if key != "ca_file" && key != "ca_cert_path" && key != "client_cert_file" && key != "client_cert_path" && key != "client_key_file" && key != "client_key_path" && key != "server_name" && key != "insecure_skip_verify" {
				continue
			}
			if len(values) != 1 || values[0] == "" {
				return fail(ErrURIOptions)
			}
			switch key {
			case "ca_file", "ca_cert_path":
				opts.CAFile = values[0]
			case "client_cert_file", "client_cert_path":
				opts.ClientCertFile = values[0]
			case "client_key_file", "client_key_path":
				opts.ClientKeyFile = values[0]
			case "server_name":
				opts.ServerName = values[0]
			case "insecure_skip_verify":
				if values[0] != "true" && values[0] != "false" {
					return fail(ErrURIOptions)
				}
				opts.InsecureSkipVerify = values[0] == "true"
			}
		}
		if p.Database != "" {
			opts.Topic = p.Database
		}
		p.PulsarOptions = opts
		p.Database = ""
		p.Name = "Pulsar · " + p.Host
		p, err = NormalizeProfile(p)
		if err != nil {
			return fail(ErrURI)
		}
		return URIImport{Profile: p, Password: password}, nil
	}
	if kind == ClickHouse && p.Database == "" {
		p.Database = "default"
	}
	if kind == SQLServer && p.Database == "" {
		p.Database = "master"
	}
	if kind == CockroachDB && p.Database == "" {
		p.Database = "defaultdb"
	}
	if kind == KWDB && p.Database == "" {
		p.Database = "defaultdb"
	}
	if kind == OpenGauss && p.Database == "" {
		p.Database = "postgres"
	}
	if kind == PostgreSQL && p.Database == "" {
		p.Database = p.Username
		if p.Database == "" {
			p.Database = "postgres"
		}
	}
	if kind == Oracle {
		for _, key := range []string{"connection_type", "schema"} {
			if values, ok := options[key]; ok {
				if len(values) != 1 || values[0] == "" {
					return fail(ErrURIOptions)
				}
				if key == "connection_type" {
					p.OracleOptions.ConnectionType = values[0]
				} else {
					p.OracleOptions.DefaultSchema = values[0]
				}
				delete(options, key)
			}
		}
	}
	if kind == SQLServer {
		canonical := url.Values{}
		for key, values := range options {
			lower := strings.ToLower(key)
			if _, exists := canonical[lower]; exists {
				return fail(ErrURIOptions)
			}
			canonical[lower] = values
		}
		options = canonical
		for _, key := range []string{"database", "encrypt", "trustservercertificate", "app name"} {
			if values, ok := options[key]; ok && len(values) != 1 {
				return fail(ErrURIOptions)
			}
		}
		if values, ok := options["database"]; ok {
			if path != "" || values[0] == "" {
				return fail(ErrURIOptions)
			}
			p.Database = values[0]
			delete(options, "database")
		}
		_, encryptSet := options["encrypt"]
		_, trustSet := options["trustservercertificate"]
		_, sslSet := options["sslmode"]
		if sslSet && (encryptSet || trustSet) {
			return fail(ErrURIOptions)
		}
		if values, ok := options["encrypt"]; ok {
			switch strings.ToLower(values[0]) {
			case "true", "mandatory", "yes", "1":
				p.TLSMode = "verify-full"
			case "disable":
				p.TLSMode = "disable"
			default:
				return fail(ErrURIOptions)
			}
			delete(options, "encrypt")
		}
		if values, ok := options["trustservercertificate"]; ok {
			switch strings.ToLower(values[0]) {
			case "true", "yes", "1":
				if p.TLSMode == "disable" {
					return fail(ErrURIOptions)
				}
				p.TLSMode = "require"
			case "false", "no", "0":
			default:
				return fail(ErrURIOptions)
			}
			delete(options, "trustservercertificate")
		}
		if values, ok := options["app name"]; ok {
			p.SQLServerOptions.ApplicationName = values[0]
			delete(options, "app name")
		}
	}
	for key, values := range options {
		if kind == SelectDB && (key == "catalog" || key == "ca_file" || key == "server_name") {
			if len(values) != 1 || values[0] == "" {
				return fail(ErrURIOptions)
			}
			switch key {
			case "catalog":
				p.SelectDBOptions.Catalog = values[0]
			case "ca_file":
				p.SelectDBOptions.CAFile = values[0]
			case "server_name":
				p.SelectDBOptions.ServerName = values[0]
			}
			continue
		}
		if kind == StarRocks && (key == "catalog" || key == "ca_file" || key == "server_name") {
			if len(values) != 1 || values[0] == "" {
				return fail(ErrURIOptions)
			}
			switch key {
			case "catalog":
				p.StarRocksOptions.Catalog = values[0]
			case "ca_file":
				p.StarRocksOptions.CAFile = values[0]
			case "server_name":
				p.StarRocksOptions.ServerName = values[0]
			}
			continue
		}
		if kind == Doris && (key == "catalog" || key == "ca_file" || key == "server_name") {
			if len(values) != 1 || values[0] == "" {
				return fail(ErrURIOptions)
			}
			switch key {
			case "catalog":
				p.DorisOptions.Catalog = values[0]
			case "ca_file":
				p.DorisOptions.CAFile = values[0]
			case "server_name":
				p.DorisOptions.ServerName = values[0]
			}
			continue
		}
		if (kind == Cloudberry || kind == OpenTenBase || kind == KWDB) && key == "schema" {
			if len(values) != 1 || values[0] == "" {
				return fail(ErrURIOptions)
			}
			p.PostgreSQLOptions.DefaultSchema = values[0]
			continue
		}
		if kind == ClickHouse && (key == "ca_file" || key == "ca_cert_path" || key == "client_cert_file" || key == "client_cert_path" || key == "client_key_file" || key == "client_key_path" || key == "server_name" || key == "insecure_skip_verify") {
			if len(values) != 1 || values[0] == "" {
				return fail(ErrURIOptions)
			}
			switch key {
			case "ca_file", "ca_cert_path":
				p.ClickHouseOptions.CAFile = values[0]
			case "client_cert_file", "client_cert_path":
				p.ClickHouseOptions.ClientCertFile = values[0]
			case "client_key_file", "client_key_path":
				p.ClickHouseOptions.ClientKeyFile = values[0]
			case "server_name":
				p.ClickHouseOptions.ServerName = values[0]
			case "insecure_skip_verify":
				if values[0] != "true" && values[0] != "false" {
					return fail(ErrURIOptions)
				}
				p.ClickHouseOptions.InsecureSkipVerify = values[0] == "true"
			}
			continue
		}
		if kind == Kafka && (key == "ca_file" || key == "ca_cert_path" || key == "client_cert_file" || key == "client_cert_path" || key == "client_key_file" || key == "client_key_path" || key == "server_name" || key == "insecure_skip_verify") {
			if len(values) != 1 || values[0] == "" {
				return fail(ErrURIOptions)
			}
			switch key {
			case "ca_file", "ca_cert_path":
				p.KafkaOptions.CAFile = values[0]
			case "client_cert_file", "client_cert_path":
				p.KafkaOptions.ClientCertFile = values[0]
			case "client_key_file", "client_key_path":
				p.KafkaOptions.ClientKeyFile = values[0]
			case "server_name":
				p.KafkaOptions.ServerName = values[0]
			case "insecure_skip_verify":
				if values[0] != "true" && values[0] != "false" {
					return fail(ErrURIOptions)
				}
				p.KafkaOptions.InsecureSkipVerify = values[0] == "true"
			}
			continue
		}
		if key != "sslmode" || len(values) != 1 {
			return fail(ErrURIOptions)
		}
		mode := strings.ToLower(values[0])
		if kind == Oracle && mode != "disable" && mode != "require" && mode != "verify-full" {
			return fail(ErrURIOptions)
		}
		if kind == SQLServer && mode != "disable" && mode != "require" && mode != "verify-full" {
			return fail(ErrURIOptions)
		}
		if kind == ClickHouse && mode != "disable" && mode != "require" && mode != "verify-full" {
			return fail(ErrURIOptions)
		}
		if kind.IsMySQLFamily() && mode != "disable" && mode != "require" && mode != "verify-full" {
			return fail(ErrURIOptions)
		}
		if (kind == PostgreSQL || kind == Cloudberry || kind == OpenTenBase || kind == KWDB) && mode != "disable" && mode != "prefer" && mode != "require" && mode != "verify-ca" && mode != "verify-full" {
			return fail(ErrURIOptions)
		}
		p.TLSMode = mode
	}
	for _, value := range []string{p.Host, p.Database, p.Username, password} {
		if !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return fail(ErrURI)
		}
	}
	p.Name = string(kind) + " · " + p.Host
	if p.Database != "" {
		p.Name += " · " + p.Database
	}
	if len([]rune(p.Name)) > 120 {
		p.Name = string([]rune(p.Name)[:120])
	}
	p, err = NormalizeProfile(p)
	if err != nil {
		return fail(ErrURI)
	}
	return URIImport{Profile: p, Password: password}, nil
}
