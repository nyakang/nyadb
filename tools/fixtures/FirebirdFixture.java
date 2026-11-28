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
                for(String sql:List.of(
                    "CREATE DOMAIN \" Count100\" AS INTEGER DEFAULT 7 NOT NULL CHECK (VALUE>=0)",
                    "CREATE TABLE \" Parent_100\" (\"A\" INTEGER NOT NULL,\"B\" INTEGER NOT NULL,CONSTRAINT \"PK Parent100\" PRIMARY KEY (\"B\",\"A\"),CONSTRAINT \"UQ Parent100\" UNIQUE (\"A\"))",
                    "CREATE TABLE \" Child%100\" (\"id\" BIGINT GENERATED ALWAYS AS IDENTITY (START WITH 10 INCREMENT BY 3) PRIMARY KEY,\"pA\" INTEGER,\"pB\" INTEGER,\"domain\" \" Count100\",\"label\" VARCHAR(24) CHARACTER SET UTF8 DEFAULT '猫' COLLATE UNICODE_CI_AI,\"raw\" VARBINARY(8),\"price\" DECIMAL(38,8) DEFAULT 1.125,\"computed\" COMPUTED BY (\"pA\"+\"pB\"),\"array\" INTEGER[0:2],CONSTRAINT \"FK Pair100\" FOREIGN KEY (\"pB\",\"pA\") REFERENCES \" Parent_100\" (\"B\",\"A\") ON UPDATE CASCADE ON DELETE SET NULL,CONSTRAINT \"CK Amount100\" CHECK (\"price\">=0))",
                    "COMMENT ON TABLE \" Child%100\" IS '复合结构 猫'",
                    "COMMENT ON COLUMN \" Child%100\".\"label\" IS '字段 备注'",
                    "CREATE DESCENDING INDEX \"Desc100\" ON \" Child%100\" (\"label\",\"pA\")",
                    "CREATE UNIQUE INDEX \"Nullable100\" ON \" Child%100\" (\"pA\")",
                    "CREATE INDEX \"Expr100\" ON \" Child%100\" COMPUTED BY (UPPER(\"label\"))",
                    "CREATE INDEX \"Partial100\" ON \" Child%100\" (\"price\") WHERE \"price\">0",
                    "ALTER INDEX \"Partial100\" INACTIVE",
                    "CREATE VIEW \"View100\" AS SELECT \"id\",\"label\",\"computed\" FROM \" Child%100\"",
                    "INSERT INTO \" Parent_100\" VALUES (1,2)",
                    "INSERT INTO \" Child%100\" (\"pA\",\"pB\",\"raw\") VALUES (1,2,X'00FF80')"
                )) statement.execute(sql);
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
                try(ResultSet r=statement.executeQuery("SELECT \"id\",\"domain\",\"label\",\"price\",\"computed\",\"raw\" FROM \" Child%100\"")) {
                    check(r.next()&&r.getLong(1)==10&&r.getInt(2)==7&&r.getString(3).equals("猫")&&r.getBigDecimal(4).toPlainString().equals("1.12500000")&&r.getInt(5)==3&&Arrays.equals(r.getBytes(6),new byte[]{0,(byte)255,(byte)128})&&!r.next(),"metadata fixture stored values");
                }
                try(ResultSet r=statement.executeQuery("SELECT \"text\" FROM \"Read101\" WHERE \"id\"=1")) {check(r.next()&&r.getString(1).equals("changed later"),"concurrent data snapshot fixture");}
                try(ResultSet r=statement.executeQuery("SELECT \"bytes\" FROM \"Limit101\" WHERE \"id\"=1")) {check(r.next(),"bounded row fixture");byte[] bytes=r.getBytes(1);check(bytes.length==1048576,"bounded row stored length");for(byte b:bytes)check(b==(byte)255,"bounded row stored bytes");}
                try(ResultSet r=statement.executeQuery("SELECT COUNT(*) FROM \"Edits102\"")) {check(r.next()&&r.getInt(1)==0,"edit delete result");}
                try(ResultSet r=statement.executeQuery("SELECT COUNT(*) FROM \"Audit102\"")) {check(r.next()&&r.getInt(1)==5,"atomic edit trigger count");}
                try(ResultSet r=statement.executeQuery("SELECT \"label\" FROM \"Recreated102\" WHERE \"id\"=1")) {check(r.next()&&r.getString(1).equals("same"),"stale incarnation deletion");}
                try(ResultSet r=statement.executeQuery("SELECT \"raw\",\"text\",\"amount\",\"flag\" FROM \"Bounds102\" WHERE \"id\"=1")) {check(r.next()&&Arrays.equals(r.getBytes(1),new byte[]{0,(byte)255,(byte)128})&&r.getString(2).equals("\u0000猫😀'--"+"猫😀".repeat(1800))&&r.getBigDecimal(3).toPlainString().equals("123456789012345678901234567890.12345678")&&!r.getBoolean(4),"typed edit stored bytes/decimal");}
                for(int id:List.of(2,3)) {try(ResultSet r=statement.executeQuery("SELECT \"raw\",\"text\" FROM \"Bounds102\" WHERE \"id\"="+id)) {check(r.next(),"empty/null edited row");if(id==2)check(r.getBytes(1).length==0&&r.getString(2).isEmpty(),"empty edit");else check(r.getBytes(1)==null&&r.getString(2)==null,"null edit");}}
                try(ResultSet r=statement.executeQuery("SELECT \"raw\" FROM \"LimitEdit102\" WHERE \"id\"=1")) {check(r.next(),"large saved blob");byte[] value=r.getBytes(1);check(value.length==1048575,"large saved length");for(byte b:value)check(b==(byte)255,"large saved bytes");}
                try(ResultSet r=statement.executeQuery("SELECT \"value\" FROM \"Concurrent102\" WHERE \"id\"=1")) {check(r.next()&&r.getInt(1)==2,"native snapshot conflict overwrote row");}
                try(ResultSet r=statement.executeQuery("SELECT \"value\" FROM \"CancelEdit102\" WHERE \"id\"=1")) {check(r.next()&&r.getInt(1)==1,"canceled update survived");}
                try(ResultSet r=statement.executeQuery("SELECT COUNT(*) FROM \"CancelAudit102\"")) {check(r.next()&&r.getInt(1)==0,"canceled trigger survived");}
                for(String fault:List.of("confirmed","lost","cancel")) {
                    try(ResultSet r=statement.executeQuery("SELECT \"label\" FROM \"GridWrite102_"+fault+"\" WHERE \"id\"=1")) {check(r.next()&&r.getString(1).equals(fault.equals("confirmed")?"retired receipt":"saved 猫"),"grid stored write "+fault);}
                    try(ResultSet r=statement.executeQuery("SELECT COUNT(*) FROM \"GridAudit102_"+fault+"\"")) {check(r.next()&&r.getInt(1)==(fault.equals("confirmed")?3:1),"grid trigger replay "+fault);}
                }
                System.out.println("independent_edit_bytes_atomicity_conflict_cancellation_unknown_commit=passed");
                System.out.println("independent_values_legacy_bytes_transactions=passed");
            }
        }
    }
}
