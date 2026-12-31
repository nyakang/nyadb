package bootstrap

import (
	"context"
	"errors"

	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/schemaagent"
	"github.com/nyakang/nyadb/internal/ui/connectioneditor"
)

func managedDriverPackages() connectioneditor.DriverPackages {
	resolve := func(kind connections.Kind, directory string) (*driverstore.Store, driverstore.Product, error) {
		if kind != connections.Access && kind != connections.Phoenix && kind != connections.Dremio && kind != connections.IRIS && kind != connections.Xugu && kind != connections.YashanDB && kind != connections.Kylin && kind != connections.DB2 && kind != connections.Firebird && kind != connections.PrestoSQL && kind != connections.H2 && kind != connections.Trino && kind != connections.ZooKeeper && kind != connections.Databend {
			return nil, driverstore.Product{}, connections.ErrInvalid
		}
		product := driverstore.Product{Key: "h2", Runtime: "java", MainClass: "com.dbx.agent.h2.H2Agent"}
		if kind == connections.PrestoSQL {
			product = driverstore.Product{Key: "prestosql", Runtime: "java", MainClass: "app.dbx.jdbc.DbxJdbcPlugin"}
		}
		if kind == connections.Access {
			product = driverstore.Product{Key: "access", Runtime: "java", MainClass: "com.dbx.agent.access.AccessAgent"}
		}
		if kind == connections.DB2 {
			product = driverstore.Product{Key: "db2", Runtime: "java", MainClass: "com.dbx.agent.db2.Db2Agent"}
		}
		if kind == connections.Phoenix {
			product = driverstore.Product{Key: "phoenix", Runtime: "java", MainClass: "app.dbx.jdbc.DbxJdbcPlugin"}
		}
		if kind == connections.Dremio {
			product = driverstore.Product{Key: "dremio", Runtime: "java", MainClass: "app.dbx.jdbc.DbxJdbcPlugin"}
		}
		if kind == connections.Xugu || kind == connections.YashanDB {
			var err error
			product, err = schemaagent.Product(kind)
			if err != nil {
				return nil, driverstore.Product{}, err
			}
		}
		if kind == connections.Kylin {
			product = driverstore.Product{Key: "kylin", Runtime: "java", MainClass: "com.dbx.agent.kylin.KylinAgent"}
		}
		if kind == connections.IRIS {
			product = driverstore.Product{Key: "iris", Runtime: "java", MainClass: "com.dbx.agent.iris.IrisAgent"}
		}
		if kind == connections.Firebird {
			product = driverstore.Product{Key: "firebird", Runtime: "java", MainClass: "com.dbx.agent.firebird.FirebirdAgent"}
		}
		if kind == connections.Databend {
			product = driverstore.Product{Key: "databend", Runtime: "java", MainClass: "com.dbx.agent.databend.DatabendAgent"}
		}
		if kind == connections.Trino {
			product = driverstore.Product{Key: "trino", Runtime: "java", MainClass: "com.dbx.agent.trino.TrinoAgent"}
		}
		if kind == connections.ZooKeeper {
			product = driverstore.Product{Key: "zookeeper", Runtime: "native"}
		}
		var store *driverstore.Store
		var err error
		if directory == "" {
			store, err = driverstore.Default()
		} else {
			store, err = driverstore.New(directory)
		}
		return store, product, err
	}
	return connectioneditor.DriverPackages{
		Remove: func(ctx context.Context, kind connections.Kind, d connections.ManagedDriver) error {
			store, product, err := resolve(kind, d.Directory)
			if err != nil || d.Key != product.Key {
				return connections.ErrInvalid
			}
			err = store.RemovePinned(ctx, d.Key, d.Version, d.SHA256)
			if errors.Is(err, driverstore.ErrBusy) {
				return connections.ErrManagedDriverInUse
			}
			return err
		},
		List: func(ctx context.Context, kind connections.Kind, directory string) ([]connections.ManagedDriver, error) {
			store, product, err := resolve(kind, directory)
			if err != nil {
				return nil, err
			}
			return store.List(ctx, product)
		},
		Import: func(ctx context.Context, kind connections.Kind, directory, file string) (connections.ManagedDriver, error) {
			store, product, err := resolve(kind, directory)
			if err != nil {
				return connections.ManagedDriver{}, err
			}
			return store.Import(ctx, product, file)
		},
		ImportJDBC: func(ctx context.Context, kind connections.Kind, directory string, request connections.JDBCImport) (connections.ManagedDriver, error) {
			store, product, err := resolve(kind, directory)
			if err != nil {
				return connections.ManagedDriver{}, err
			}
			if kind != connections.H2 || request.Profile != "h2-custom" {
				return connections.ManagedDriver{}, connections.ErrInvalid
			}
			return store.ImportJDBC(ctx, product, request)
		},
	}
}
