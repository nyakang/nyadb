package engines

import (
	"os"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestSpark353RealSQLMetadataAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_SPARK_IT") != "1" {
		t.Skip("requires explicit disposable Apache Spark Thrift Server")
	}
	verifyThriftWorkbench(t, connections.Spark, " USING parquet")
}
