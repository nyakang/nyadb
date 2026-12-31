package connections

import "regexp"

// IsHiveServer2 selects the common native Thrift transport and SQL quoting.
func (k Kind) IsHiveServer2() bool { return k == Hive || k == Spark || k == Kyuubi || k == Impala }

// gohive issues an unquoted USE during connection establishment.
var thriftDatabase = regexp.MustCompile("^[a-zA-Z_][a-zA-Z_0-9]{0,127}$")
