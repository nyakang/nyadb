    // NyaDB: Jaybird's encoder can silently replace unmappable SQL text with
    // question marks. Validate with this original physical attachment's actual
    // driver codec, including explicit legacy encoding overrides, before any
    // statement is prepared or a one-shot transaction begins.
    private void validateSQLText(String sql) {
        if (sql == null) throw com.dbx.agent.AgentRpcError.requestRejected("Missing SQL text");
        uncheckedVoid(() -> {
            var nativeConnection = requireConnection().unwrap(org.firebirdsql.jdbc.FirebirdConnection.class);
            var encoding = nativeConnection.getFbDatabase().getEncoding();
            if (!sql.equals(encoding.decodeFromCharset(encoding.encodeToCharset(sql)))) {
                throw com.dbx.agent.AgentRpcError.requestRejected(
                    "SQL text cannot be represented losslessly by the original Firebird connection encoding");
            }
        });
    }

    @Override
    public com.dbx.agent.QueryResult executeQuery(String sql, String schema, com.dbx.agent.ExecuteQueryOptions options) {
        validateSQLText(sql);
        return super.executeQuery(sql, schema, options);
    }

    @Override
    public com.dbx.agent.QueryPageResult executeQueryPage(String sql, String schema, com.dbx.agent.QueryPageOptions options) {
        validateSQLText(sql);
        return super.executeQueryPage(sql, schema, options);
    }

    @Override
    public com.dbx.agent.QueryPageResult startTableRead(String sql, String schema, com.dbx.agent.QueryPageOptions options) {
        validateSQLText(sql);
        return super.startTableRead(sql, schema, options);
    }

    @Override
    public com.dbx.agent.QueryResult executeTransaction(java.util.List<String> statements, String schema) {
        if (statements == null) throw com.dbx.agent.AgentRpcError.requestRejected("Missing SQL statements");
        for (String sql : statements) validateSQLText(sql);
        return super.executeTransaction(statements, schema);
    }

    @Override
    public com.dbx.agent.QueryResult executeBatch(java.util.List<String> statements, String schema) {
        if (statements == null) throw com.dbx.agent.AgentRpcError.requestRejected("Missing SQL statements");
        for (String sql : statements) validateSQLText(sql);
        return super.executeBatch(statements, schema);
    }

