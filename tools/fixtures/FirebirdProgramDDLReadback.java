import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.*;
import java.util.*;

/** Replay adapter-generated complete standalone declarations through unchanged Jaybird. */
public final class FirebirdProgramDDLReadback {
    static void check(boolean ok, String message) { if (!ok) throw new IllegalStateException(message); }
    static String scalar(Connection c, String sql) throws Exception {
        try (Statement s = c.createStatement(); ResultSet r = s.executeQuery(sql)) {
            check(r.next(), "missing result"); String value = r.getString(1); check(!r.next(), "ambiguous result"); return value;
        }
    }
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
    static String parameterSQL(String kind, String name) {
        boolean function = kind.equals("function");
        String fields = function ? "P.RDB$ARGUMENT_POSITION,P.RDB$ARGUMENT_NAME,P.RDB$ARGUMENT_MECHANISM," : "P.RDB$PARAMETER_TYPE,P.RDB$PARAMETER_NUMBER,P.RDB$PARAMETER_NAME,P.RDB$PARAMETER_MECHANISM,";
        fields += "CASE WHEN P.RDB$FIELD_SOURCE STARTING WITH 'RDB$' THEN '<generated>' ELSE TRIM(TRAILING FROM P.RDB$FIELD_SOURCE) END,P.RDB$DEFAULT_SOURCE,P.RDB$NULL_FLAG,P.RDB$RELATION_NAME,P.RDB$FIELD_NAME,F.RDB$FIELD_TYPE,F.RDB$FIELD_SUB_TYPE,F.RDB$FIELD_PRECISION,F.RDB$FIELD_SCALE,F.RDB$CHARACTER_LENGTH,F.RDB$CHARACTER_SET_ID,COALESCE(P.RDB$COLLATION_ID,F.RDB$COLLATION_ID),F.RDB$SEGMENT_LENGTH,F.RDB$DIMENSIONS,F.RDB$NULL_FLAG,";
        // Inherited declarations must retain whether collation is overridden.
        fields += "CASE WHEN P.RDB$FIELD_SOURCE STARTING WITH 'RDB$' AND P.RDB$RELATION_NAME IS NULL THEN NULL ELSE P.RDB$COLLATION_ID END";
        return "SELECT " + fields + " FROM " + (function ? "RDB$FUNCTION_ARGUMENTS" : "RDB$PROCEDURE_PARAMETERS") + " P LEFT JOIN RDB$FIELDS F ON F.RDB$FIELD_NAME=P.RDB$FIELD_SOURCE WHERE P.RDB$PACKAGE_NAME IS NULL AND P." + (function ? "RDB$FUNCTION_NAME" : "RDB$PROCEDURE_NAME") + "=" + literal(name) + " ORDER BY " + (function ? "P.RDB$ARGUMENT_POSITION" : "P.RDB$PARAMETER_TYPE,P.RDB$PARAMETER_NUMBER");
    }
    static void rejected(Connection c, String sql) throws Exception {
        try (Statement s = c.createStatement()) {
            try (ResultSet r = s.executeQuery(sql)) {
                while (r.next()) r.getObject(1);
            } catch (SQLException e) {
                check("42000".equals(e.getSQLState()) && e.getErrorCode() == 335544879, "expected native constraint failure, got " + e.getSQLState() + "/" + e.getErrorCode() + ": " + e.getMessage());
                return;
            }
        }
        throw new IllegalStateException("lost native domain or NOT NULL constraint");
    }
    public static void main(String[] args) throws Exception {
        Properties properties = new Properties();
        properties.setProperty("user", "SYSDBA"); properties.setProperty("password", System.getenv("NYADB_FIREBIRD_PASSWORD"));
        Path directory = Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
        String sourceURL = System.getenv("NYADB_FIREBIRD_JDBC_URL"), targetURL = System.getenv("NYADB_FIREBIRD_REPLAY_JDBC_URL");
        check(targetURL != null && !targetURL.equals(sourceURL), "separate replay database");
        String[][] names = {{"procedure"," Proc109"},{"function"," Fun109"},{"procedure","Types109"},{"function","DomainReturn109"},{"function","TypeReturn109"},{"function","ColumnReturn109"},{"procedure","Overrides109"},{"procedure","Empty109"},{"function","Long109"},{"function"," '猫\".109"}};
        try (Connection original = DriverManager.getConnection(sourceURL, properties); Connection target = DriverManager.getConnection(targetURL, properties); Statement write = target.createStatement()) {
            // Dependencies belong to the fixture. Every routine declaration is
            // consumed verbatim from the adapter, without supplying its signature.
            write.execute("CREATE DOMAIN \" Domain109\" AS VARCHAR(12) CHARACTER SET UTF8 DEFAULT '猫' NOT NULL CHECK (CHAR_LENGTH(VALUE)>0) COLLATE UNICODE_CI_AI");
            write.execute("CREATE TABLE \" Table109\" (\" Value109\" NUMERIC(18,4))");
            for (int i = 0; i < names.length; i++) {
                String file = "program109-" + (char)('a'+i) + ".sql";
                write.execute(Files.readString(directory.resolve(file)));
                String query = parameterSQL(names[i][0], names[i][1]);
                List<List<String>> before = rows(original,query), after = rows(target,query);
                check(before.equals(after), "parameter metadata mismatch " + file + "\noriginal=" + before + "\nreplay=" + after);
                boolean function = names[i][0].equals("function");
                String routine = function ? "FUNCTION" : "PROCEDURE";
                query = "SELECT RDB$" + routine + "_SOURCE,RDB$SQL_SECURITY," + (function ? "RDB$DETERMINISTIC_FLAG,RDB$RETURN_ARGUMENT" : "RDB$PROCEDURE_INPUTS,RDB$PROCEDURE_OUTPUTS,RDB$PROCEDURE_TYPE") + " FROM RDB$" + routine + "S WHERE RDB$PACKAGE_NAME IS NULL AND RDB$" + routine + "_NAME=" + literal(names[i][1]);
                check(rows(original,query).equals(rows(target,query)), "complete body/policy mismatch " + file);
            }
            for (Connection c : new Connection[]{original,target}) {
                check("猫7".equals(scalar(c,"SELECT \" Fun109\"(NULL) FROM RDB$DATABASE")), "TYPE OF ignores domain nullability and keeps default");
                check("猫".equals(scalar(c,"SELECT \"DomainReturn109\"() FROM RDB$DATABASE")), "domain return");
                check(scalar(c,"SELECT \"TypeReturn109\"() FROM RDB$DATABASE") == null, "TYPE OF nullable return");
                check("1.2345".equals(scalar(c,"SELECT \"ColumnReturn109\"() FROM RDB$DATABASE")), "TYPE OF COLUMN precision");
                check("1.00000000".equals(scalar(c,"SELECT \"out\" FROM \" Proc109\"('猫',NULL,1.2345)")), "procedure defaults and decimal return");
                check("猫".equals(scalar(c,"SELECT O FROM \"Overrides109\"")), "parameter collation/default override");
                check("12".equals(scalar(c,"SELECT \"Long109\"() FROM RDB$DATABASE")), "full long body");
                check("3".equals(scalar(c,"SELECT \" '猫\"\".109\"() FROM RDB$DATABASE")), "quoted Unicode name and default");
                rejected(c,"SELECT \"out\" FROM \" Proc109\"(NULL,NULL,1)");
                rejected(c,"SELECT \"out\" FROM \" Proc109\"('',NULL,1)");
                rejected(c,"SELECT O FROM \"Overrides109\"(NULL)");
                rejected(c,"SELECT \" '猫\"\".109\"(NULL) FROM RDB$DATABASE");
                try (Statement call = c.createStatement()) {
                    call.execute("EXECUTE PROCEDURE \"Empty109\"");
                    call.execute("EXECUTE PROCEDURE \"Types109\"(" + String.join(",",Collections.nCopies(20,"NULL")) + ")");
                }
            }
        }
        System.out.println("program109_independent_ten_complete_DDL_replays_parameter_metadata_and_native_behavior=passed");
    }
}
