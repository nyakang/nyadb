import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.*;
import java.util.*;

/** Native replay and independent full catalog comparison of original trigger declarations. */
public final class FirebirdTriggerDDLReadback {
    static void check(boolean ok, String message) { if (!ok) throw new IllegalStateException(message); }
    static String literal(String text) { return "'" + text.replace("'", "''") + "'"; }
    static List<List<String>> rows(Connection c, String sql) throws Exception {
        List<List<String>> out = new ArrayList<>();
        try (Statement s = c.createStatement(); ResultSet r = s.executeQuery(sql)) {
            while (r.next()) {
                List<String> row = new ArrayList<>();
                for (int i = 1; i <= r.getMetaData().getColumnCount(); i++) row.add(r.getString(i));
                out.add(row);
            }
        }
        return out;
    }
    static String scalar(Connection c, String sql) throws Exception {
        List<List<String>> result = rows(c,sql); check(result.size()==1 && result.get(0).size()==1,"missing scalar"); return result.get(0).get(0);
    }
    static void behavior(Connection c, String url, Properties properties) throws Exception {
        try (Statement write=c.createStatement()) {
            write.executeUpdate("DELETE FROM \" Audit110\"");
            write.executeUpdate("INSERT INTO \" Trigger110\" VALUES (1,0)");
            check("1".equals(scalar(c,"SELECT V FROM \" Trigger110\" WHERE ID=1")),"original long BEFORE INSERT body");
            write.executeUpdate("UPDATE \" Trigger110\" SET V=V+2 WHERE ID=1");
            check("4".equals(scalar(c,"SELECT V FROM \" Trigger110\" WHERE ID=1")),"original long BEFORE UPDATE body");
            write.executeUpdate("DELETE FROM \" Trigger110\" WHERE ID=1");
            check(rows(c,"SELECT EVENT_NAME FROM \" Audit110\" ORDER BY EVENT_NAME").equals(List.of(List.of("DELETE"),List.of("INSERT"),List.of("UPDATE"))),"all DML events retained");
            write.executeUpdate("DELETE FROM \" Audit110\"");
            write.execute("ALTER TRIGGER \"AuditDDL110\" ACTIVE");
            write.execute("CREATE TABLE \"NativeDDL110\"(ID INTEGER)");
            write.execute("DROP TABLE \"NativeDDL110\"");
            write.execute("ALTER TRIGGER \"AuditDDL110\" INACTIVE");
            check(rows(c,"SELECT EVENT_NAME FROM \" Audit110\" ORDER BY EVENT_NAME").equals(List.of(List.of("CREATE"),List.of("DROP"))),"native DDL event context: "+rows(c,"SELECT EVENT_NAME FROM \" Audit110\" ORDER BY EVENT_NAME"));
            write.executeUpdate("DELETE FROM \" Audit110\"");
            write.execute("ALTER TRIGGER \"AuditConnect110\" ACTIVE");
            try (Connection attachment=DriverManager.getConnection(url,properties)) {
                check("1".equals(scalar(attachment,"SELECT COUNT(*) FROM \" Audit110\" WHERE EVENT_NAME='CONNECT'")),"native connect event");
            }
            write.execute("ALTER TRIGGER \"AuditConnect110\" INACTIVE");
        }
    }
    public static void main(String[] args) throws Exception {
        Properties properties=new Properties();properties.setProperty("user","SYSDBA");properties.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
        Path directory=Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
        String sourceURL=System.getenv("NYADB_FIREBIRD_JDBC_URL"),targetURL=System.getenv("NYADB_FIREBIRD_REPLAY_JDBC_URL");
        check(targetURL!=null && !targetURL.equals(sourceURL),"separate native replay database");
        List<String> names=Files.readAllLines(directory.resolve("trigger110.names"));
        try(Connection original=DriverManager.getConnection(sourceURL,properties);Connection target=DriverManager.getConnection(targetURL,properties);Statement write=target.createStatement()) {
            write.execute("CREATE TABLE \" Trigger110\"(ID INTEGER,V INTEGER)");
            write.execute("CREATE TABLE \" Audit110\"(EVENT_NAME VARCHAR(40))");
            write.execute("CREATE VIEW \" TriggerView110\" AS SELECT ID,V FROM \" Trigger110\"");
            for(int i=0;i<names.size();i++) {
                String ddl=Files.readString(directory.resolve(String.format("trigger110-%03d.sql",i)));
                write.execute(ddl);
                String query="SELECT RDB$TRIGGER_NAME,RDB$RELATION_NAME,RDB$TRIGGER_TYPE,RDB$TRIGGER_SEQUENCE,RDB$TRIGGER_INACTIVE,RDB$SQL_SECURITY,RDB$TRIGGER_SOURCE,RDB$FLAGS,RDB$ENGINE_NAME,RDB$ENTRYPOINT FROM RDB$TRIGGERS WHERE RDB$TRIGGER_NAME="+literal(names.get(i));
                List<List<String>> before=rows(original,query),after=rows(target,query);
                check(before.size()==1 && before.equals(after),"complete trigger catalog mismatch "+names.get(i)+"\noriginal="+before+"\nreplay="+after);
            }
            behavior(original,sourceURL,properties);
            behavior(target,targetURL,properties);
        }
        System.out.println("trigger110_independent_"+names.size()+"_complete_DDL_replays_full_catalog_and_native_DML_DDL_connect_behavior=passed");
    }
}
