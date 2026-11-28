        // Modified by NyaDB: preserve JDBC binary bytes before JSON serialization.
        if (sqlType == Types.BLOB || sqlType == Types.BINARY
                || sqlType == Types.VARBINARY || sqlType == Types.LONGVARBINARY) {
            return unchecked(() -> {
                if (sqlType == Types.BLOB) {
                    String name = resultSet.getMetaData().getColumnTypeName(index);
                    if ("BLOB SUB_TYPE TEXT".equalsIgnoreCase(name)) {
                        return decodeLegacyText(resultSet.getString(index));
                    }
                    if (!"BLOB SUB_TYPE BINARY".equalsIgnoreCase(name)) {
                        throw new java.sql.SQLFeatureNotSupportedException("Unsupported Firebird BLOB subtype");
                    }
                }
                return com.dbx.agent.JdbcExecutor.bytesToHex(resultSet.getBytes(index));
            });
        }
