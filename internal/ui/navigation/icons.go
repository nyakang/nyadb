package navigation

import (
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

// The main navigator reuses the branded, pinned PNGs already shipped by the
// connection chooser. The symbols are an offline fallback, never Navicat assets.
func profileBrand(kind connections.Kind, p theme.Palette) (asset, fallback string, color ui.Color) {
	switch kind {
	case connections.TDengine:
		return "", "database", ui.Hex("#0089d0")
	case connections.IoTDB:
		return "", "database", ui.Hex("#4f7cac")
	case connections.HBase:
		return "", "database", ui.Hex("#a5251d")
	case connections.Turso:
		return "", "database", ui.Hex("#4f46e5")
	case connections.QuestDB:
		return "", "database", ui.Hex("#e43957")
	case connections.Cloudberry:
		return "", "database", ui.Hex("#59a2d4")
	case connections.OpenTenBase:
		return "", "database", ui.Hex("#00a870")
	case connections.TDSQL:
		return "", "database", ui.Hex("#44aee0")
	case connections.PolarDB:
		return "", "database", ui.Hex("#33c84c")
	case connections.GreatSQL:
		return "", "database", ui.Hex("#1989ca")
	case connections.Dolt:
		return "", "database", ui.Hex("#2d8cff")
	case connections.Consul:
		return "", "database", ui.Hex("#ca2171")
	case connections.ZooKeeper:
		return "", "database", ui.Hex("#e96c25")
	case connections.Etcd:
		return "", "database", ui.Hex("#419eda")
	case connections.Neo4j:
		return "", "database", ui.Hex("#008cc1")
	case connections.NebulaGraph, connections.Nebula:
		return "", "database", ui.Hex("#4f80ff")
	case connections.Weaviate:
		return "", "database", ui.Hex("#00a88f")
	case connections.Milvus:
		return "", "database", ui.Hex("#00a1ea")
	case connections.ChromaDB:
		return "", "database", ui.Hex("#e5a52b")
	case connections.Qdrant:
		return "", "database", ui.Hex("#dc244c")
	case connections.Dameng:
		return "达梦", "dm-type", p.Purple
	case connections.DuckDB:
		return "DuckDB", "duckdb-type", p.Gold
	case connections.MySQL:
		return "MySQL", "mysql-type", p.Blue
	case connections.MariaDB:
		return "MariaDB", "maria-type", p.Gold
	case connections.OceanBase:
		return "OceanBase", "ocean-type", p.Blue
	case connections.TiDB:
		return "TiDB", "database", p.Error
	case connections.Elasticsearch:
		return "", "database", p.Blue
	case connections.Easysearch:
		return "", "database", ui.Hex("#4066d5")
	case connections.Meilisearch:
		return "", "database", ui.Hex("#ff5c8d")
	case connections.CouchDB:
		return "", "database", p.Error
	case connections.Solr:
		return "", "database", ui.Hex("#d9411e")
	case connections.Redis:
		return "Redis", "redis-type", p.Error
	case connections.MongoDB:
		return "MongoDB", "mongo-type", p.Green
	case connections.DynamoDB:
		return "", "database", ui.Hex("#4053a5")
	case connections.Oracle:
		return "Oracle", "oracle-type", p.Error
	case connections.SQLServer:
		return "SQL Server", "mssql-type", p.Gold
	case connections.CockroachDB:
		return "CockroachDB", "database", p.Purple
	case connections.KWDB:
		return "KWDB", "database", ui.Hex("#1c60e0")
	case connections.OpenGauss:
		return "openGauss", "database", p.Blue
	case connections.GaussDB:
		return "GaussDB", "database", p.Blue
	case connections.Kingbase:
		return "KingbaseES", "database", p.Error
	case connections.PostgreSQL, connections.Postgres:
		return "PostgreSQL", "postgres-type", p.Blue
	case connections.SQLite:
		return "SQLite", "sqlite-type", p.Gold
	case connections.PrestoSQL:
		return "PrestoSQL", "database", ui.Hex("#dd5a9b")
	case connections.Trino:
		return "Trino", "database", ui.Hex("#dd5a9b")
	case connections.StarRocks:
		return "", "database", p.Gold
	case connections.Doris, connections.SelectDB:
		return "", "database", p.Blue
	case connections.ClickHouse:
		return "", "database", p.Gold
	default:
		return "", "database", p.Muted
	}
}

func BrandIcon(c *ui.Context, kind connections.Kind, size float32) {
	palette := theme.Colors(c)

	asset, fallback, color := profileBrand(kind, palette)
	icons, _ := theme.BundledConnectionIcons()
	if bitmap := icons[asset]; bitmap != nil {
		ui.Image(c, bitmap).Size(size, size).Fit(ui.Contain)
		return
	}
	theme.Icon(c, fallback, size, color)
}

// Keep the engine's recognizable artwork in every lifecycle state. A native
// corner badge conveys status without replacing or tinting the brand bitmap.
func NavigationIcon(c *ui.Context, kind connections.Kind, status string, size float32) {
	if kind.IsMySQLFamily() {
		palette := theme.Colors(c)
		ink := palette.Muted
		switch status {
		case "已连接":
			ink = palette.Success
		case "连接中":
			ink = palette.Warning
		case "连接失败":
			ink = palette.Error
		}
		ui.Box(c).Size(size, size).Children(func() {
			BrandIcon(c, kind, size)
		}).DrawOver(func(p *ui.Painter, r ui.Rect) {
			diameter := size * .34
			badge := ui.Rect{X: r.X + r.W - diameter, Y: r.Y + r.H - diameter, W: diameter, H: diameter}
			p.Fill(badge, ink, diameter/2)
			p.Stroke(badge, palette.Sidebar, diameter/2, 1)
		})
		return
	}
	BrandIcon(c, kind, size)
}

// ConfigureDisclosure uses the MyGo fork's solid triangle with its own hit target.
func ConfigureDisclosure(state *ui.OutlineState[string]) {
	if state == nil {
		return
	}
	state.Disclosure = ui.OutlineTriangle
	state.DisclosureSize = 10 // independent hit target; visible triangle ~6 DIPs
}
