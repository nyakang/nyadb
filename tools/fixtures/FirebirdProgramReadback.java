import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.*;
import java.util.Objects;
import java.util.Properties;

/** Compare complete original sources independently through unchanged Jaybird. */
public final class FirebirdProgramReadback {
    static void check(boolean ok, String message) { if (!ok) throw new IllegalStateException(message); }
    static String scalar(Connection connection, String sql) throws Exception {
        try (Statement read = connection.createStatement(); ResultSet r = read.executeQuery(sql)) {
            check(r.next(), "missing source"); String value = r.getString(1); check(!r.next(), "ambiguous source"); return value;
        }
    }
    public static void main(String[] args) throws Exception {
        Properties properties = new Properties();
        properties.setProperty("user", "SYSDBA"); properties.setProperty("password", System.getenv("NYADB_FIREBIRD_PASSWORD"));
        Path directory = Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
        String sourceURL = System.getenv("NYADB_FIREBIRD_JDBC_URL"), targetURL = System.getenv("NYADB_FIREBIRD_REPLAY_JDBC_URL");
        check(targetURL != null && !targetURL.equals(sourceURL), "separate replay database");
        String[][] fragments = {
            {"long", "SELECT RDB$FUNCTION_SOURCE FROM RDB$FUNCTIONS WHERE RDB$FUNCTION_NAME=' F108' AND RDB$PACKAGE_NAME IS NULL"},
            {"package-header", "SELECT RDB$PACKAGE_HEADER_SOURCE FROM RDB$PACKAGES WHERE RDB$PACKAGE_NAME='P108'"},
            {"package-body", "SELECT RDB$PACKAGE_BODY_SOURCE FROM RDB$PACKAGES WHERE RDB$PACKAGE_NAME='P108'"},
            {"trigger", "SELECT RDB$TRIGGER_SOURCE FROM RDB$TRIGGERS WHERE RDB$TRIGGER_NAME=' T108_BEFORE'"},
            {"view", "SELECT RDB$VIEW_SOURCE FROM RDB$RELATIONS WHERE RDB$RELATION_NAME=' V108'"},
            {"procedure", "SELECT RDB$PROCEDURE_SOURCE FROM RDB$PROCEDURES WHERE RDB$PROCEDURE_NAME=' P108' AND RDB$PACKAGE_NAME IS NULL"},
        };
        try (Connection original = DriverManager.getConnection(sourceURL, properties)) {
            for (String[] fragment : fragments) {
                check(Objects.equals(Files.readString(directory.resolve("program108-" + fragment[0] + ".sql")), scalar(original, fragment[1])), "complete original source " + fragment[0]);
            }
            check(scalar(original, "SELECT RDB$FUNCTION_SOURCE FROM RDB$FUNCTIONS WHERE RDB$FUNCTION_NAME='F' AND RDB$PACKAGE_NAME='P108'") == null, "member has no own stored body");
            check(scalar(original, "SELECT RDB$PROCEDURE_SOURCE FROM RDB$PROCEDURES WHERE RDB$PROCEDURE_NAME='Q' AND RDB$PACKAGE_NAME='P108'") == null, "packaged procedure has no own stored body");
            check(scalar(original, "SELECT RDB$FUNCTION_SOURCE FROM RDB$FUNCTIONS WHERE RDB$FUNCTION_NAME='UDF108' AND RDB$PACKAGE_NAME IS NULL") == null, "external function has no stored body");
        }
        // Replay fragments with fixture-owned declarations/types/trigger policy.
        // This verifies complete sources, not a complete routine DDL exporter.
        try (Connection target = DriverManager.getConnection(targetURL, properties); Statement write = target.createStatement()) {
            write.execute("CREATE FUNCTION \"ReplayLong108\" RETURNS INTEGER AS " + Files.readString(directory.resolve("program108-long.sql")));
            write.execute("CREATE PACKAGE \"ReplayPackage108\" AS " + Files.readString(directory.resolve("program108-package-header.sql")));
            write.execute("CREATE PACKAGE BODY \"ReplayPackage108\" AS " + Files.readString(directory.resolve("program108-package-body.sql")));
            write.execute("CREATE PROCEDURE \"ReplayProc108\"(\" x\" INTEGER DEFAULT 3) RETURNS (\" y\" INTEGER) AS " + Files.readString(directory.resolve("program108-procedure.sql")));
            write.execute("CREATE TABLE \" T108\"(\"ID\" INTEGER)");
            write.execute("CREATE TRIGGER \"ReplayTrigger108\" FOR \" T108\" ACTIVE BEFORE INSERT OR UPDATE POSITION 7 " + Files.readString(directory.resolve("program108-trigger.sql")));
            write.execute("CREATE VIEW \"ReplayView108\" AS " + Files.readString(directory.resolve("program108-view.sql")));
            write.executeUpdate("INSERT INTO \" T108\" VALUES (1)");
            check("12".equals(scalar(target, "SELECT \"ReplayLong108\"() FROM RDB$DATABASE")), "long body replay");
            check("21".equals(scalar(target, "SELECT \"ReplayPackage108\".\"F\"() FROM RDB$DATABASE")), "package function replay");
            check("22".equals(scalar(target, "SELECT * FROM \"ReplayPackage108\".\"Q\"")), "package procedure replay");
            check("4".equals(scalar(target, "SELECT * FROM \"ReplayProc108\"")), "procedure fragment replay");
            check("9".equals(scalar(target, "SELECT * FROM \"ReplayView108\"")), "view/trigger fragment replay");
        }
        System.out.println("program108_independent_complete_sources_and_fragment_replay=passed");
    }
}
