import java.nio.charset.Charset;
import java.sql.*;
import java.util.*;

/** Owned Firebird fixture setup and independent native byte/transaction readback. */
public final class FirebirdFixture {
    static void check(boolean value, String message) { if (!value) throw new IllegalStateException(message); }
    static byte[] payload() { byte[] bytes = new byte[1024*1024]; for(int i=0;i<bytes.length;i++) bytes[i]=(byte)i; return bytes; }
    public static void main(String[] args) throws Exception {
        Properties props=new Properties();props.setProperty("user","SYSDBA");props.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
        try(Connection connection=DriverManager.getConnection(System.getenv("NYADB_FIREBIRD_JDBC_URL"),props);Statement statement=connection.createStatement()) {
            if (args[0].equals("seed")) {
                statement.execute("CREATE TABLE \"NativeTypes99\" (\"id\" BIGINT PRIMARY KEY, \"amount\" DECIMAL(38,8), \"text\" VARCHAR(100) CHARACTER SET UTF8, \"binary\" BLOB SUB_TYPE BINARY, \"note\" BLOB SUB_TYPE TEXT CHARACTER SET UTF8, \"flag\" BOOLEAN, \"stamp\" TIMESTAMP WITH TIME ZONE)");
                try(PreparedStatement insert=connection.prepareStatement("INSERT INTO \"NativeTypes99\" VALUES (?,?,?,?,?,?,CURRENT_TIMESTAMP)")) {
                    insert.setLong(1,Long.MAX_VALUE);insert.setBigDecimal(2,new java.math.BigDecimal("123456789012345678901234567890.12345678"));insert.setString(3,"原始 猫");insert.setBytes(4,payload());insert.setString(5,"备注 猫".repeat(16384));insert.setBoolean(6,true);check(insert.executeUpdate()==1,"seed insert");
                    insert.setLong(1,2);insert.setNull(2,Types.DECIMAL);insert.setString(3,"");insert.setBytes(4,new byte[0]);insert.setString(5,"");insert.setNull(6,Types.BOOLEAN);check(insert.executeUpdate()==1,"empty insert");
                    insert.setLong(1,3);insert.setNull(3,Types.VARCHAR);insert.setNull(4,Types.BLOB);insert.setNull(5,Types.CLOB);check(insert.executeUpdate()==1,"null insert");
                }
                statement.execute("CREATE TABLE TX99 (ID INTEGER PRIMARY KEY, VALUE_TEXT VARCHAR(100) CHARACTER SET UTF8)");
                statement.execute("INSERT INTO TX99 VALUES (1,'original')");
                for(String charset:List.of("GBK","GB18030","BIG5")) {
                    String table="LEGACY99_"+charset;
                    statement.execute("CREATE TABLE "+table+" (ID INTEGER PRIMARY KEY, VALUE_TEXT VARCHAR(100) CHARACTER SET ISO8859_1)");
                    try(Connection raw=DriverManager.getConnection(System.getenv("NYADB_FIREBIRD_JDBC_URL").replace("charSet=UTF8","charSet=ISO8859_1"),props);
                        PreparedStatement insert=raw.prepareStatement("INSERT INTO "+table+" VALUES (1,?)")) {
                        insert.setBytes(1,"中文".getBytes(Charset.forName(charset)));check(insert.executeUpdate()==1,"legacy seed");
                    }
                }
                statement.execute("CREATE TABLE UNKNOWN_BLOB99 (ID INTEGER PRIMARY KEY, VALUE_BLOB BLOB SUB_TYPE -7)");
                statement.execute("INSERT INTO UNKNOWN_BLOB99 VALUES (1,CAST(X'00FF' AS BLOB SUB_TYPE -7))");
                System.out.println("seed=passed");
            } else {
                try(ResultSet r=statement.executeQuery("SELECT * FROM \"NativeTypes99\" WHERE \"id\"=9223372036854775807")) {
                    check(r.next(),"missing original");check(r.getLong(1)==Long.MAX_VALUE,"bigint");check(r.getBigDecimal(2).toPlainString().equals("123456789012345678901234567890.12345678"),"decimal");check(r.getString(3).equals("原始 猫"),"text");check(Arrays.equals(r.getBytes(4),payload()),"binary");check(r.getString(5).equals("备注 猫".repeat(16384)),"text blob");
                }
                try(ResultSet r=statement.executeQuery("SELECT VALUE_TEXT FROM TX99 WHERE ID=1")) {check(r.next()&&r.getString(1).equals("committed"),"explicit transaction result");}
                for(String charset:List.of("GBK","GB18030","BIG5")) {
                    try(Connection raw=DriverManager.getConnection(System.getenv("NYADB_FIREBIRD_JDBC_URL").replace("charSet=UTF8","charSet=ISO8859_1"),props);
                        Statement read=raw.createStatement();ResultSet r=read.executeQuery("SELECT VALUE_TEXT FROM LEGACY99_"+charset+" WHERE ID=1")) {check(r.next()&&Arrays.equals(r.getBytes(1),"中文修改".getBytes(Charset.forName(charset))),"legacy write bytes "+charset);}
                }
                try(ResultSet r=statement.executeQuery("SELECT COUNT(*) FROM TX99")) {check(r.next()&&r.getInt(1)==1,"unknown replay");}
                System.out.println("independent_values_legacy_bytes_transactions=passed");
            }
        }
    }
}
