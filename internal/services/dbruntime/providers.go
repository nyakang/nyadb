package dbruntime

import (
	"context"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/access"
	"github.com/nyakang/nyadb/internal/services/cassandra"
	"github.com/nyakang/nyadb/internal/services/chromadb"
	clickhousesvc "github.com/nyakang/nyadb/internal/services/clickhouse"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/consul"
	"github.com/nyakang/nyadb/internal/services/couchdb"
	"github.com/nyakang/nyadb/internal/services/dameng"
	"github.com/nyakang/nyadb/internal/services/databend"
	"github.com/nyakang/nyadb/internal/services/db2"
	"github.com/nyakang/nyadb/internal/services/doris"
	"github.com/nyakang/nyadb/internal/services/dremio"
	"github.com/nyakang/nyadb/internal/services/duckdb"
	"github.com/nyakang/nyadb/internal/services/dynamodb"
	"github.com/nyakang/nyadb/internal/services/easysearch"
	"github.com/nyakang/nyadb/internal/services/elasticsearch"
	"github.com/nyakang/nyadb/internal/services/engines"
	"github.com/nyakang/nyadb/internal/services/etcd"
	"github.com/nyakang/nyadb/internal/services/firebird"
	h2svc "github.com/nyakang/nyadb/internal/services/h2"
	"github.com/nyakang/nyadb/internal/services/hbase"
	"github.com/nyakang/nyadb/internal/services/influxdb"
	"github.com/nyakang/nyadb/internal/services/influxdb3"
	"github.com/nyakang/nyadb/internal/services/iotdb"
	"github.com/nyakang/nyadb/internal/services/iris"
	kafkasvc "github.com/nyakang/nyadb/internal/services/kafka"
	"github.com/nyakang/nyadb/internal/services/kylin"
	"github.com/nyakang/nyadb/internal/services/manticore"
	"github.com/nyakang/nyadb/internal/services/meilisearch"
	"github.com/nyakang/nyadb/internal/services/milvus"
	mongosvc "github.com/nyakang/nyadb/internal/services/mongodb"
	"github.com/nyakang/nyadb/internal/services/mqtt"
	mysqlsvc "github.com/nyakang/nyadb/internal/services/mysql"
	"github.com/nyakang/nyadb/internal/services/nacos"
	"github.com/nyakang/nyadb/internal/services/nebula"
	"github.com/nyakang/nyadb/internal/services/neo4j"
	oraclesvc "github.com/nyakang/nyadb/internal/services/oracle"
	"github.com/nyakang/nyadb/internal/services/phoenix"
	"github.com/nyakang/nyadb/internal/services/prestosql"
	pulsarsvc "github.com/nyakang/nyadb/internal/services/pulsar"
	"github.com/nyakang/nyadb/internal/services/qdrant"
	"github.com/nyakang/nyadb/internal/services/questdb"
	"github.com/nyakang/nyadb/internal/services/rabbitmq"
	redissvc "github.com/nyakang/nyadb/internal/services/redis"
	rocketmqsvc "github.com/nyakang/nyadb/internal/services/rocketmq"
	"github.com/nyakang/nyadb/internal/services/rqlite"
	"github.com/nyakang/nyadb/internal/services/schemaagent"
	"github.com/nyakang/nyadb/internal/services/selectdb"
	"github.com/nyakang/nyadb/internal/services/solr"
	"github.com/nyakang/nyadb/internal/services/sqlserver"
	"github.com/nyakang/nyadb/internal/services/starrocks"
	"github.com/nyakang/nyadb/internal/services/tdengine"
	"github.com/nyakang/nyadb/internal/services/trino"
	"github.com/nyakang/nyadb/internal/services/turso"
	"github.com/nyakang/nyadb/internal/services/victoriametrics"
	"github.com/nyakang/nyadb/internal/services/weaviate"
	"github.com/nyakang/nyadb/internal/services/zookeeper"
)

func RegisterBuiltins(m *Manager, mysqlTemplate *mysqlsvc.MySQLSessionManager) {
	m.Register(connections.ManticoreSearch, ProviderFunc(manticore.OpenSession))
	m.Register(connections.PrestoSQL, prestosql.Provider{})
	m.Register(connections.Databend, databend.Provider{})
	m.Register(connections.Access, access.Provider{})
	m.Register(connections.DB2, db2.Provider{})
	m.Register(connections.Phoenix, phoenix.Provider{})
	m.Register(connections.Dremio, dremio.Provider{})
	m.Register(connections.IRIS, iris.Provider{})
	m.Register(connections.Xugu, schemaagent.Provider{})
	m.Register(connections.Vastbase, schemaagent.Provider{})
	m.Register(connections.Cache, schemaagent.Provider{})
	m.Register(connections.UXDB, schemaagent.Provider{})
	m.Register(connections.Vertica, schemaagent.Provider{})
	m.Register(connections.HighGo, schemaagent.Provider{})
	m.Register(connections.GBase8a, schemaagent.Provider{})
	m.Register(connections.GBase8s, schemaagent.Provider{})
	m.Register(connections.GBase8c, schemaagent.Provider{})
	m.Register(connections.Oscar, schemaagent.Provider{})
	m.Register(connections.YashanDB, schemaagent.Provider{})
	m.Register(connections.Kylin, kylin.Provider{})
	m.Register(connections.Firebird, firebird.Provider{})
	m.Register(connections.ZooKeeper, ProviderFunc(zookeeper.OpenSession))
	m.Register(connections.TDengine, ProviderFunc(tdengine.OpenSession))
	m.Register(connections.IoTDB, ProviderFunc(iotdb.OpenSession))
	m.Register(connections.HBase, ProviderFunc(hbase.OpenSession))
	m.Register(connections.QuestDB, ProviderFunc(questdb.OpenSession))
	m.Register(connections.RQLite, ProviderFunc(rqlite.OpenSession))
	m.Register(connections.Turso, ProviderFunc(turso.OpenSession))
	m.Register(connections.H2, ProviderFunc(h2svc.OpenSession))
	m.Register(connections.SelectDB, ProviderFunc(selectdb.OpenSession))
	m.Register(connections.Etcd, ProviderFunc(etcd.OpenSession))
	m.Register(connections.Consul, ProviderFunc(consul.OpenSession))
	m.Register(connections.Neo4j, ProviderFunc(neo4j.OpenSession))
	m.Register(connections.NebulaGraph, ProviderFunc(nebula.OpenSession))
	m.Register(connections.VictoriaMetrics, ProviderFunc(victoriametrics.OpenSession))
	m.Register(connections.DynamoDB, ProviderFunc(dynamodb.OpenSession))
	m.Register(connections.Milvus, ProviderFunc(milvus.OpenSession))
	m.Register(connections.Weaviate, ProviderFunc(weaviate.OpenSession))
	m.Register(connections.InfluxDB, ProviderFunc(influxdb.OpenSession))
	m.Register(connections.InfluxDB3, ProviderFunc(influxdb3.OpenSession))
	m.Register(connections.ChromaDB, ProviderFunc(chromadb.OpenSession))
	m.Register(connections.Qdrant, ProviderFunc(qdrant.OpenSession))
	m.Register(connections.Meilisearch, ProviderFunc(meilisearch.OpenSession))
	m.Register(connections.CouchDB, ProviderFunc(couchdb.OpenSession))
	m.Register(connections.Cassandra, ProviderFunc(cassandra.OpenSession))
	m.Register(connections.Solr, ProviderFunc(solr.OpenSession))
	m.Register(connections.Easysearch, ProviderFunc(easysearch.OpenSession))
	m.Register(connections.Elasticsearch, ProviderFunc(elasticsearch.OpenSession))
	m.Register(connections.Trino, ProviderFunc(trino.OpenSession))
	m.Register(connections.StarRocks, ProviderFunc(starrocks.OpenSession))
	m.Register(connections.Doris, ProviderFunc(doris.OpenSession))
	m.Register(connections.Dameng, ProviderFunc(dameng.OpenSession))
	m.Register(connections.Redis, ProviderFunc(redissvc.OpenSession))
	m.Register(connections.MongoDB, ProviderFunc(mongosvc.OpenSession))
	m.Register(connections.Oracle, ProviderFunc(oraclesvc.OpenSession))
	m.Register(connections.DuckDB, ProviderFunc(duckdb.OpenSession))
	m.Register(connections.SQLServer, ProviderFunc(sqlserver.OpenSession))
	m.Register(connections.ClickHouse, ProviderFunc(clickhousesvc.OpenSession))
	m.Register(connections.MQTT, ProviderFunc(mqtt.OpenSession))
	m.Register(connections.RabbitMQ, ProviderFunc(rabbitmq.OpenSession))
	m.Register(connections.Kafka, ProviderFunc(kafkasvc.OpenSession))
	m.Register(connections.RocketMQ, ProviderFunc(rocketmqsvc.OpenSession))
	m.Register(connections.Pulsar, ProviderFunc(pulsarsvc.OpenSession))
	m.Register(connections.Nacos, ProviderFunc(nacos.OpenSession))
	for _, kind := range []connections.Kind{connections.MySQL, connections.MariaDB, connections.TiDB, connections.OceanBase, connections.TDSQL, connections.PolarDB, connections.GreatSQL, connections.Dolt} {
		m.Register(kind, ProviderFunc(func(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
			return mysqlsvc.OpenSession(ctx, p, password, mysqlTemplate)
		}))
	}
	for _, kind := range []connections.Kind{connections.PostgreSQL, connections.Cloudberry, connections.OpenTenBase, connections.CockroachDB, connections.KWDB, connections.OpenGauss, connections.GaussDB, connections.Kingbase, connections.SQLite} {
		m.Register(kind, ProviderFunc(func(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
			return engines.OpenSession(ctx, p, password)
		}))
	}
	m.Register(connections.Ignite, ProviderFunc(engines.OpenSession))
	m.Register(connections.Ignite3, ProviderFunc(engines.OpenSession))
	m.Register(connections.Hive, ProviderFunc(engines.OpenSession))
	m.Register(connections.Impala, ProviderFunc(engines.OpenSession))
	m.Register(connections.Kyuubi, ProviderFunc(engines.OpenSession))
	m.Register(connections.Spark, ProviderFunc(engines.OpenSession))
	m.Register(connections.Exasol, ProviderFunc(engines.OpenSession))
}

// Administration returns an operation-bound optional backend interface.
func (m *Manager) Administration(id int64) mysqlsvc.Administration {
	s, e := m.Session(id)
	if e != nil {
		return nil
	}
	p, e := contract.Require[interface {
		Administration() mysqlsvc.Administration
	}](s)
	if e != nil {
		return nil
	}
	return &administration{Administration: p.Administration(), id: id, generation: s.Generation(), session: s.(*session)}
}
