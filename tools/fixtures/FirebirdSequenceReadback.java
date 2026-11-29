import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.*;
import java.util.Objects;
import java.util.Properties;

/** Independent unchanged-Jaybird metadata and executable sequence replay. */
public final class FirebirdSequenceReadback {
    static void check(boolean ok, String message) {
        if (!ok) throw new IllegalStateException(message);
    }
    static String quote(String name) { return "\"" + name.replace("\"", "\"\"") + "\""; }
    public static void main(String[] args) throws Exception {
        Properties properties = new Properties();
        properties.setProperty("user", "SYSDBA");
        properties.setProperty("password", System.getenv("NYADB_FIREBIRD_PASSWORD"));
        Path directory = Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
        String sourceURL = System.getenv("NYADB_FIREBIRD_JDBC_URL");
        String targetURL = System.getenv("NYADB_FIREBIRD_REPLAY_JDBC_URL");
        check(targetURL != null && !targetURL.equals(sourceURL), "independent target database");
        String[] names = {" seq107", "seq107", "Seq107", "seq.107", "seq\"猫107", "seq'107", "seqzero107"};
        long[] starts = {100, 200, 300, 9223372036854775805L, -9223372036854775805L, -17, 0};
        long[] increments = {-2, 3, 5, -7, 7, -1, 1};
        try (Connection original = DriverManager.getConnection(sourceURL, properties);
             Connection target = DriverManager.getConnection(targetURL, properties);
             PreparedStatement catalog = original.prepareStatement("SELECT RDB$INITIAL_VALUE,RDB$GENERATOR_INCREMENT,RDB$DESCRIPTION FROM RDB$GENERATORS WHERE RDB$GENERATOR_NAME=? AND COALESCE(RDB$SYSTEM_FLAG,0)=0");
             Statement write = target.createStatement(); Statement read = original.createStatement()) {
            for (int i = 0; i < names.length; i++) {
                catalog.setString(1, names[i]);
                String sql = Files.readString(directory.resolve("sequence107-" + i + ".sql"));
                try (ResultSet r = catalog.executeQuery()) {
                    check(r.next() && r.getLong(1) == starts[i] && r.getLong(2) == increments[i], "native exact settings " + i);
                    check(sql.equals("CREATE SEQUENCE " + quote(names[i]) + " START WITH " + r.getLong(1) + " INCREMENT BY " + r.getLong(2) + ";"), "complete exact declaration " + i);
                    if (i == 0) check(Objects.equals(r.getString(3), "  original 猫\n" + "Unicode source ' ".repeat(520) + "  "), "native complete comment");
                    check(!r.next(), "unique exact generator");
                }
                write.execute(sql.substring(0, sql.length() - 1));
                for (long want : new long[]{starts[i], starts[i] + increments[i]}) {
                    try (ResultSet r = write.executeQuery("SELECT NEXT VALUE FOR " + quote(names[i]) + " FROM RDB$DATABASE")) {
                        check(r.next() && r.getLong(1) == want && !r.next(), "independent replay exact next value " + i);
                    }
                }
                try (ResultSet r = read.executeQuery("SELECT GEN_ID(" + quote(names[i]) + ",0) FROM RDB$DATABASE")) {
                    check(r.next() && r.getLong(1) == starts[i] + increments[i] && !r.next(), "metadata did not advance original generator " + i);
                }
            }
        }
        System.out.println("sequence107_independent_exact_names_settings_and_seven_DDL_replays=passed");
    }
}
