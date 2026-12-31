package connectioneditor

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) draftProfile() (connections.Profile, error) {
	p := s.connectionDraft
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return p, fieldError("连接名称", "常规", "请输入连接名称")
	}
	if err := s.advanceEngineOptions(&p); err != nil {
		return p, err
	}
	if err := s.advanceDraft(&p); err != nil {
		return p, err
	}
	if err := s.advanceMySQLSSH(&p); err != nil {
		return p, err
	}
	if err := s.advanceMySQLHTTP(&p); err != nil {
		return p, err
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return p, fieldError("连接名称", "常规", "请输入连接名称")
	}
	if p.Kind == connections.Access {
		return s.validateAccessDraft(p)
	}
	if p.Kind == connections.SQLite {
		if strings.TrimSpace(p.Database) == "" {
			return p, fieldError("数据库文件", "常规", "请选择 SQLite 数据库文件")
		}
		return p, nil
	}
	if p.Kind == connections.DuckDB {
		if strings.TrimSpace(p.Database) == "" {
			return p, fieldError("数据库文件", "常规", "请输入 DuckDB 文件路径或 :memory:")
		}
		return p, nil
	}
	if p.Kind == connections.H2 {
		if p.H2Options.Mode == "file" {
			p.Database = h2FileBasePath(p.Database)
		}
		if p.H2Options.Mode == "tcp" || p.H2Options.Mode == "ssl" {
			port, err := strconv.ParseUint(strings.TrimSpace(s.connectionPort), 10, 16)
			if err != nil || port == 0 {
				return p, fieldError("端口", "常规", "端口必须是 1–65535 之间的数字")
			}
			p.Port = uint16(port)
		}
		checked, err := connections.NormalizeProfile(p)
		if err != nil {
			return p, fieldError("H2 数据库", "常规", "请检查 H2 模式、数据库、主机和驱动设置")
		}
		return checked, nil
	}
	if p.Kind == connections.Oracle && strings.TrimSpace(p.Database) == "" {
		return p, fieldError("服务名 / SID", "常规", "请输入 Oracle 服务名或 SID")
	}
	if p.Kind == connections.SQLServer && strings.TrimSpace(p.Database) == "" {
		return p, fieldError("初始数据库", "常规", "请输入此连接绑定的 SQL Server 数据库")
	}
	if p.Kind.IsPostgreSQLFamily() && strings.TrimSpace(p.Database) == "" {
		if p.Kind == connections.Cloudberry || p.Kind == connections.OpenTenBase || p.Kind == connections.KWDB {
			descriptor, _ := connections.Describe(p.Kind)
			return p, fieldError("初始数据库", "常规", fmt.Sprintf(locales.Text("请输入此连接绑定的 %s 数据库"), descriptor.Label))
		}
		if p.Kind == connections.Kingbase {
			return p, fieldError("初始数据库", "常规", "请输入此连接绑定的 KingbaseES 数据库")
		}
		if p.Kind == connections.GaussDB {
			return p, fieldError("初始数据库", "常规", "请输入此连接绑定的 GaussDB 数据库")
		}
		if p.Kind == connections.OpenGauss {
			return p, fieldError("初始数据库", "常规", "请输入此连接绑定的 openGauss 数据库")
		}
		if p.Kind == connections.CockroachDB {
			return p, fieldError("初始数据库", "常规", "请输入此连接绑定的 CockroachDB 数据库")
		}
		return p, fieldError("初始数据库", "常规", "请输入此连接绑定的 PostgreSQL 数据库")
	}
	port, err := strconv.ParseUint(strings.TrimSpace(s.connectionPort), 10, 16)
	if err != nil || port == 0 {
		return p, fieldError("端口", "常规", "端口必须是 1–65535 之间的数字")
	}
	p.Port = uint16(port)
	if p.Kind == connections.PrestoSQL {
		if e := s.validatePrestoSQLDraft(p); e != nil {
			return p, e
		}
	}
	if p.Kind == connections.DB2 {
		return s.validateDB2Draft(p)
	}
	if p.Kind == connections.Phoenix {
		return s.validatePhoenixDraft(p)
	}
	if p.Kind == connections.Dremio {
		return s.validateDremioDraft(p)
	}
	if isSchemaAgent(p.Kind) {
		return s.validateSchemaAgentDraft(p)
	}
	if p.Kind == connections.Kylin {
		return s.validateKylinDraft(p)
	}
	if p.Kind == connections.IRIS {
		return s.validateIRISDraft(p)
	}
	if p.Kind == connections.Firebird {
		if e := s.validateFirebirdDraft(p); e != nil {
			return p, e
		}
	}
	if p.Kind == connections.Databend {
		if e := s.validateDatabendDraft(p); e != nil {
			return p, e
		}
	}
	if p.Kind == connections.ZooKeeper {
		if e := s.validateZooKeeperDraft(p); e != nil {
			return p, e
		}
	}
	if p.Kind == connections.RQLite {
		if e := s.validateRQLiteDraft(p); e != nil {
			return p, e
		}
	}
	if p.Kind == connections.Consul {
		if e := s.validateConsulDraft(p); e != nil {
			return p, e
		}
	}
	if p.Kind == connections.Etcd {
		if e := s.validateEtcdDraft(p); e != nil {
			return p, e
		}
	}
	if p.Kind == connections.Neo4j {
		if e := s.validateNeo4jDraft(p); e != nil {
			return p, e
		}
	}
	if p.Kind == connections.VictoriaMetrics {
		if err := s.validateVictoriaMetricsDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.InfluxDB {
		if err := s.validateInfluxDBDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.InfluxDB3 {
		if err := s.validateInfluxDB3Draft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.Milvus {
		if err := s.validateMilvusDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.Weaviate {
		if err := s.validateWeaviateDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.ChromaDB {
		if err := s.validateChromaDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.Qdrant {
		if err := s.validateQdrantDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.Meilisearch {
		if err := s.validateMeilisearchDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.CouchDB {
		if err := s.validateCouchDBDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.Cassandra {
		if err := s.validateCassandraDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.Solr {
		if err := s.validateSolrDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.Easysearch {
		if err := s.validateEasysearchDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.Elasticsearch {
		if err := s.validateElasticsearchDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.DynamoDB {
		if err := s.validateDynamoDBDraft(p); err != nil {
			return p, err
		}
	}
	if p.Kind == connections.Trino && p.TLSMode == "disable" && s.connectionSecret != "" {
		return p, fieldError("Trino TLS 模式", "SSL", "Trino 使用密码时必须启用 HTTPS")
	}
	if strings.TrimSpace(p.Host) == "" {
		return p, fieldError("主机", "常规", "请输入数据库主机")
	}
	return p, nil
}

func (s *State) Save() {
	var p connections.Profile
	var err error
	if s.connectionDraft.ID != 0 && s.connectionDraft.Kind.IsMySQLFamily() {
		p, err = s.prepareConnectionConfigurations()
	} else {
		p, err = s.draftProfile()
	}
	if err != nil {
		s.validationError(err)
		return
	}
	if s.profileService == nil {
		s.connectionError = locales.Text("连接档案尚未接入本地存储")
		return
	}
	s.prepareInitialSQLRefs(&p)
	var before connections.Profile
	if p.ID > 0 {
		before, err = s.profileService.Get(context.Background(), p.ID)
		if err != nil {
			s.connectionError = locales.Text("读取原连接失败：") + err.Error()
			return
		}
		if p.Kind == connections.Etcd && before.EtcdOptions.Auth != p.EtcdOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("etcd 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.RQLite && before.RQLiteOptions.Auth != p.RQLiteOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("RQLite 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.Consul && before.ConsulOptions.Auth != p.ConsulOptions.Auth && s.connectionPasswordLoadFailed {
			s.connectionError = locales.Text("无法读取系统保存的密码，请先解锁密钥库")
			return
		}
		if p.Kind == connections.Neo4j && before.Neo4jOptions.Auth != p.Neo4jOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("Neo4j 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.VictoriaMetrics && before.VictoriaMetricsOptions.Auth != p.VictoriaMetricsOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("VictoriaMetrics 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.InfluxDB && (before.InfluxDBOptions.Auth != p.InfluxDBOptions.Auth || before.InfluxDBOptions.ServerVersion != p.InfluxDBOptions.ServerVersion) && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("InfluxDB 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.InfluxDB3 && before.InfluxDB3Options.Auth != p.InfluxDB3Options.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("InfluxDB3 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.Milvus && (before.MilvusOptions.Auth != p.MilvusOptions.Auth || before.Username != p.Username) && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("Milvus 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.Weaviate && before.WeaviateOptions.Auth != p.WeaviateOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("Weaviate 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.ChromaDB && before.ChromaOptions.Auth != p.ChromaOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("ChromaDB 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.Qdrant && before.QdrantOptions.Auth != p.QdrantOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("Qdrant 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.CouchDB && before.CouchDBOptions.Auth != p.CouchDBOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("CouchDB 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.Meilisearch && before.MeilisearchOptions.Auth != p.MeilisearchOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("Meilisearch 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.Solr && before.SolrOptions.Auth != p.SolrOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("Solr 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.Cassandra && before.CassandraOptions.Auth != p.CassandraOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("Cassandra 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.Easysearch && before.EasysearchOptions.Auth != p.EasysearchOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("Easysearch 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
		if p.Kind == connections.Elasticsearch && before.ElasticsearchOptions.Auth != p.ElasticsearchOptions.Auth && s.connectionPasswordLoadFailed {
			s.validationError(fieldError("Elasticsearch 认证方式", "常规", "更改认证方式前请先解锁凭据存储"))
			return
		}
	}
	var saved connections.Profile
	var writtenInitialSQL []string
	completed := false
	defer func() {
		if s.cleanupInitialSQL == nil {
			return
		}
		candidates := writtenInitialSQL
		if completed {
			if before.MySQLAdvanced.InitialSQLID != "" {
				candidates = append(candidates, before.MySQLAdvanced.InitialSQLID)
			}
			for _, v := range before.Variants {
				if v.MySQLAdvanced.InitialSQLID != "" {
					candidates = append(candidates, v.MySQLAdvanced.InitialSQLID)
				}
			}
		}
		if len(candidates) > 0 {
			if err := s.cleanupInitialSQL(candidates); err != nil {
				s.connectionError += "；" + locales.Text("初始 SQL 清理失败；记录已保留，可重试") + ": " + err.Error()
			}
		}
	}()
	if p.ID > 0 {
		saved, err = s.profileService.Update(context.Background(), p)
	} else {
		saved, err = s.profileService.Create(context.Background(), p)
	}
	if err != nil {
		s.connectionError = locales.Text("保存失败（连接名称可能重复或配置无效）：") + err.Error()
		return
	}
	var undoDatabaseSecrets func() error
	if saved.Kind.IsMySQLFamily() {
		writtenInitialSQL, err = s.persistInitialSQL(saved)
		if err != nil {
			var rollbackErr error
			if p.ID == 0 {
				rollbackErr = s.profileService.Delete(context.Background(), saved.ID)
			} else {
				_, rollbackErr = s.profileService.Update(context.Background(), before)
			}
			s.connectionError = locales.Text("加密初始 SQL 保存失败，已尝试恢复原配置：") + errors.Join(err, rollbackErr).Error()
			return
		}
		undoDatabaseSecrets, err = s.connectionPasswordUndo(saved, before)
		if err != nil {
			if p.ID == 0 {
				err = errors.Join(err, s.profileService.Delete(context.Background(), saved.ID))
			} else {
				_, rollbackErr := s.profileService.Update(context.Background(), before)
				err = errors.Join(err, rollbackErr)
			}
			s.connectionError = locales.Text("读取旧数据库凭据失败（已尝试恢复连接配置）：") + err.Error()
			return
		}
		if err := s.persistConnectionPasswords(saved, before); err != nil {
			if p.ID == 0 {
				if rollbackErr := s.profileService.Delete(context.Background(), saved.ID); rollbackErr != nil {
					err = fmt.Errorf(locales.Text("%w；回滚新连接失败：%v"), err, rollbackErr)
				}
			} else if _, rollbackErr := s.profileService.Update(context.Background(), before); rollbackErr != nil {
				err = fmt.Errorf(locales.Text("%w；回滚连接配置失败：%v"), err, rollbackErr)
			}
			s.connectionError = locales.Text("系统密钥库保存密码失败（连接配置已尝试回滚）：") + err.Error()
			return
		}
	}
	if saved.Kind == connections.ManticoreSearch || saved.Kind == connections.PrestoSQL || saved.Kind == connections.Databend || saved.Kind == connections.Access || saved.Kind == connections.Dremio || saved.Kind == connections.IRIS || saved.Kind == connections.Xugu || saved.Kind == connections.YashanDB || saved.Kind == connections.Kylin || saved.Kind == connections.DB2 || saved.Kind == connections.Firebird || saved.Kind == connections.TDengine || saved.Kind == connections.IoTDB || saved.Kind == connections.HBase || saved.Kind == connections.Turso || saved.Kind == connections.QuestDB || saved.Kind == connections.RQLite || saved.Kind == connections.H2 || saved.Kind.IsIgnite() || saved.Kind.IsHiveServer2() || saved.Kind == connections.NebulaGraph || saved.Kind == connections.Exasol || saved.Kind.IsPostgreSQLFamily() || saved.Kind == connections.ZooKeeper || saved.Kind == connections.Consul || saved.Kind == connections.Etcd || saved.Kind == connections.Neo4j || saved.Kind == connections.VictoriaMetrics || saved.Kind == connections.InfluxDB || saved.Kind == connections.InfluxDB3 || saved.Kind == connections.Milvus || saved.Kind == connections.Weaviate || saved.Kind == connections.ChromaDB || saved.Kind == connections.Qdrant || saved.Kind == connections.Meilisearch || saved.Kind == connections.CouchDB || saved.Kind == connections.Cassandra || saved.Kind == connections.Solr || saved.Kind == connections.Elasticsearch || saved.Kind == connections.Easysearch || saved.Kind == connections.ClickHouse || saved.Kind == connections.Doris || saved.Kind == connections.SelectDB || saved.Kind == connections.StarRocks || saved.Kind == connections.Trino || saved.Kind == connections.SQLServer || saved.Kind == connections.Oracle || saved.Kind == connections.Dameng || saved.Kind == connections.MongoDB || saved.Kind == connections.Redis || saved.Kind == connections.DynamoDB {
		s.connectionMainConfig = s.currentConnectionSnapshot()
		if err := s.persistConnectionPasswords(saved, before); err != nil {
			if p.ID == 0 {
				err = errors.Join(err, s.profileService.Delete(context.Background(), saved.ID))
			} else {
				_, restoreErr := s.profileService.Update(context.Background(), before)
				err = errors.Join(err, restoreErr)
			}
			s.connectionError = locales.Text("系统密钥库保存密码失败（连接配置已尝试回滚）：") + err.Error()
			return
		}
	}
	if saved.Kind.IsMySQLFamily() {
		if err := s.persistTunnelSecrets(saved, before); err != nil {
			if undoDatabaseSecrets != nil {
				err = errors.Join(err, undoDatabaseSecrets())
			}
			if p.ID == 0 {
				err = errors.Join(err, s.profileService.Delete(context.Background(), saved.ID))
			} else {
				_, rollbackErr := s.profileService.Update(context.Background(), before)
				err = errors.Join(err, rollbackErr)
			}
			s.connectionError = locales.Text("隧道凭据保存失败（已尝试恢复连接配置）：") + err.Error()
			return
		}
	}
	completed = true
	s.Close()
	if s.saved != nil {
		s.saved(saved)
	}
}
