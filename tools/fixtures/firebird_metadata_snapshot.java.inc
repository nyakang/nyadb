    // NyaDB: configure the actual retained metadata attachment on its first
    // query. afterConnect uses a temporary pool checkout, so setting it there
    // would not establish a snapshot for the owning logical session.
    private boolean metadataSnapshot;
    private boolean writeSnapshot;
    private Connection snapshotConnection;
    private boolean snapshotOriginalReadOnly;
    private int snapshotOriginalIsolation;

    @Override
    protected void beforeQueryExecution(Connection connection, int timeoutSecs) throws Exception {
        super.beforeQueryExecution(connection, timeoutSecs);
        if ((metadataSnapshot || writeSnapshot) && connection.getAutoCommit()) {
            snapshotOriginalReadOnly = connection.isReadOnly();
            snapshotOriginalIsolation = connection.getTransactionIsolation();
            snapshotConnection = connection;
            connection.setTransactionIsolation(Connection.TRANSACTION_REPEATABLE_READ);
            connection.setReadOnly(!writeSnapshot);
            connection.setAutoCommit(false);
        }
    }

    @Override
    protected void beforePooledConnectionReturn(Connection connection) throws Exception {
        if (snapshotConnection == connection) {
            // Restore on the idle owner before asynchronous physical eviction.
            // Hikari's proxy close also resets these dirty attributes.
            connection.setReadOnly(snapshotOriginalReadOnly);
            connection.setTransactionIsolation(snapshotOriginalIsolation);
            snapshotConnection = null;
        }
        super.beforePooledConnectionReturn(connection);
    }

