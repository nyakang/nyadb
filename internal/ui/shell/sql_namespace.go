package shell

import (
	"path/filepath"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *State) sqlNamespace(id int64, database string) contract.NamespaceRef {
	n := s.runtime.Namespace(id, database)
	if n.Catalog != "" || n.Schema != "" {
		return n
	}
	for _, p := range s.navigation.Profiles() {
		if p.ID != id {
			continue
		}
		switch p.Kind {
		case connections.VictoriaMetrics, connections.Weaviate:
			return contract.NamespaceRef{ProfileID: id}
		case connections.ManticoreSearch:
			return contract.NamespaceRef{ProfileID: id, Catalog: "Manticore"}
		case connections.InfluxDB, connections.Milvus, connections.NebulaGraph:
			if database == "" {
				database = p.Database
			}
			return contract.NamespaceRef{ProfileID: id, Catalog: database}
		case connections.InfluxDB3:
			if database == "" {
				database = p.Database
			}
			return contract.NamespaceRef{ProfileID: id, Catalog: database, Schema: "iox"}
		case connections.TDengine:
			if database == "" {
				database = p.Database
			}
			return contract.NamespaceRef{ProfileID: id, Catalog: database}
		case connections.IoTDB:
			if database == "" {
				database = p.Database
			}
			return contract.NamespaceRef{ProfileID: id, Catalog: database}
		case connections.QuestDB:
			return contract.NamespaceRef{ProfileID: id, Catalog: "qdb"}
		case connections.SelectDB:
			return contract.NamespaceRef{ProfileID: id, Catalog: p.SelectDBOptions.Catalog, Schema: database}
		case connections.GBase8a, connections.Neo4j, connections.Cassandra, connections.MySQL, connections.MariaDB, connections.TiDB, connections.OceanBase, connections.TDSQL, connections.PolarDB, connections.GreatSQL, connections.Dolt:
			return contract.NamespaceRef{ProfileID: id, Catalog: database}
		case connections.Access:
			return contract.NamespaceRef{ProfileID: id, Catalog: filepath.Base(p.Database)}
		case connections.DB2, connections.Phoenix, connections.Dremio, connections.IRIS, connections.Xugu, connections.YashanDB, connections.Oscar, connections.Vastbase, connections.GBase8c, connections.GBase8s, connections.HighGo, connections.UXDB, connections.Cache, connections.Vertica, connections.Kylin, connections.Ignite, connections.Ignite3, connections.Hive, connections.Spark, connections.Kyuubi, connections.Impala, connections.Exasol, connections.PostgreSQL, connections.Cloudberry, connections.OpenTenBase, connections.CockroachDB, connections.KWDB, connections.OpenGauss, connections.GaussDB, connections.Kingbase, connections.SQLServer:
			return contract.NamespaceRef{ProfileID: id, Catalog: p.Database, Schema: database}
		}
	}
	return contract.NamespaceRef{ProfileID: id, Schema: database}
}
