import java.nio.charset.Charset;
import java.sql.*;
import java.util.*;

/** Check committed native bytes independently of the agent and its decoder. */
public final class FirebirdSQLEncodingReadback120 {
    static void check(boolean ok, String message) { if (!ok) throw new IllegalStateException(message); }
    public static void main(String[] args) throws Exception {
        Properties props = new Properties();
        props.setProperty("user", "SYSDBA");
        props.setProperty("password", System.getenv("NYADB_FIREBIRD_PASSWORD"));
        String[] text = {"中文😀", "中文", "中文😀", "中文", "café", "café €", "中文", "中文😀", "中文"};
        String[] bytesCharset = {"UTF-8", "UTF-8", "UTF-8", "UTF-8", "UTF-8", "UTF-8", "GBK", "GB18030", "Big5"};
        Set<Integer> supplementary = Set.of(0, 2, 7);
        try (Connection c = DriverManager.getConnection(System.getenv("NYADB_FIREBIRD_JDBC_URL"), props);
             Statement s = c.createStatement()) {
            if (args.length == 1 && args[0].equals("ui")) {
                try (ResultSet r = s.executeQuery("SELECT ID,TXT,HEX_ENCODE(CAST(TXT AS VARBINARY(320))) FROM UI_ENCODING120")) {
                    check(r.next() && r.getInt(1) == 2 && r.getString(2).equals("中文") && r.getString(3).equalsIgnoreCase("E4B8ADE69687") && !r.next(), "SQL workspace rejected write or exact recovery changed");
                }
                System.out.println("encoding120_independent_SQL_workspace_rejection_and_explicit_original_recovery=passed");
                return;
            }
            for (int i = 0; i < text.length; i++) {
                try (ResultSet r = s.executeQuery("SELECT ID,HEX_ENCODE(CAST(TXT AS VARBINARY(320))) FROM ENCODING120_" + i + " ORDER BY ID")) {
                    check(r.next() && r.getInt(1) == 1, "missing original representable row " + i);
                    check(HexFormat.of().formatHex(text[i].getBytes(Charset.forName(bytesCharset[i]))).equalsIgnoreCase(r.getString(2)), "stored original bytes differ " + i);
                    if (supplementary.contains(i)) {
                        check(r.next() && r.getInt(1) == 2, "missing supplementary row " + i);
                        check(HexFormat.of().formatHex("outside 😀 𐀀".getBytes(Charset.forName(bytesCharset[i]))).equalsIgnoreCase(r.getString(2)), "stored supplementary bytes differ " + i);
                    }
                    check(r.next() && r.getInt(1) == 3 && r.getString(2).equalsIgnoreCase("6166746572"), "original executor failed to recover " + i);
                    check(!r.next(), "rejected or rolled-back request left native writes " + i);
                }
            }
        }
        System.out.println("encoding120_independent_original_bytes_no_lossy_writes_no_batch_prefix_manual_rollback_and_recovery=passed");
    }
}
