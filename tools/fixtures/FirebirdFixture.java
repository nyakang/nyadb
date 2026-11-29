import java.nio.charset.Charset;
import java.sql.*;
import java.util.*;

/** Owned Firebird fixture setup and independent native byte/transaction readback. */
public final class FirebirdFixture {
    static void check(boolean value, String message) { if (!value) throw new IllegalStateException(message); }
    static byte[] payload() { byte[] bytes = new byte[1024*1024]; for(int i=0;i<bytes.length;i++) bytes[i]=(byte)i; return bytes; }
    public static void main(String[] args) throws Exception {
        Properties props=new Properties();props.setProperty("user","SYSDBA");props.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
        if(args[0].equals("ready")) {
            // Docker's forwarded TCP port can accept before Firebird is ready.
            // Retry only this read-only connection probe, never fixture writes.
            props.setProperty("connectTimeout","2");
            long deadline=System.nanoTime()+java.util.concurrent.TimeUnit.SECONDS.toNanos(45);
            for(int attempt=1;;attempt++) {
                try(Connection c=DriverManager.getConnection(System.getenv("NYADB_FIREBIRD_JDBC_URL"),props);Statement s=c.createStatement();ResultSet r=s.executeQuery("SELECT RDB$GET_CONTEXT('SYSTEM','ENGINE_VERSION') FROM RDB$DATABASE")) {
                    check(r.next(),"ready version missing");String version=r.getString(1);
                    check(version.equals(System.getenv("NYADB_FIREBIRD_EXPECT_VERSION"))&&!r.next(),"ready native version mismatch");
                    System.out.println("read_only_native_ready="+version+" attempts="+attempt);return;
                } catch(SQLException e) {
                    System.out.println("read_only_ready_attempt="+attempt+" SQLSTATE="+e.getSQLState()+" code="+e.getErrorCode());
                    if(e.getSQLState()==null||!e.getSQLState().startsWith("08")||System.nanoTime()>=deadline)throw e;
                    Thread.sleep(200);
                }
            }
        }
        try(Connection connection=DriverManager.getConnection(System.getenv("NYADB_FIREBIRD_JDBC_URL"),props);Statement statement=connection.createStatement()) {
            if (args[0].equals("seed")) {
                try(ResultSet version=statement.executeQuery("SELECT RDB$GET_CONTEXT('SYSTEM','ENGINE_VERSION') FROM RDB$DATABASE")) {
                    check(version.next(),"native version absent");String actual=version.getString(1);
                    check(actual.equals(System.getenv("NYADB_FIREBIRD_EXPECT_VERSION"))&&!version.next(),"native version does not match requested engine");
                    java.nio.file.Files.writeString(java.nio.file.Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"),"engine-version.txt"),actual);
                }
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
                statement.execute("CREATE TABLE EXPORT103 (ID INTEGER PRIMARY KEY, RAW BLOB SUB_TYPE BINARY, TXT BLOB SUB_TYPE TEXT CHARACTER SET UTF8, AMOUNT DECIMAL(38,8), FLAG BOOLEAN, STAMP TIME WITH TIME ZONE)");
                try(PreparedStatement insert=connection.prepareStatement("INSERT INTO EXPORT103 VALUES(?,?,?,?,?,TIME '12:34:56.7891 Asia/Shanghai')")) {
                    insert.setInt(1,1);insert.setBytes(2,payload());insert.setString(3,"\u0000猫😀'--".repeat(8192));insert.setBigDecimal(4,new java.math.BigDecimal("123456789012345678901234567890.12345678"));insert.setBoolean(5,true);check(insert.executeUpdate()==1,"export large row");
                    insert.setInt(1,2);insert.setBytes(2,new byte[0]);insert.setString(3,"");insert.setNull(4,Types.DECIMAL);insert.setBoolean(5,false);check(insert.executeUpdate()==1,"export empty row");
                    insert.setInt(1,3);insert.setNull(2,Types.BLOB);insert.setNull(3,Types.CLOB);insert.setNull(5,Types.BOOLEAN);check(insert.executeUpdate()==1,"export null row");
                }
                statement.execute("CREATE TABLE EXPORT_SELECTED103 (ID INTEGER PRIMARY KEY, TXT BLOB SUB_TYPE TEXT CHARACTER SET UTF8, RAW VARBINARY(3))");
                try(PreparedStatement insert=connection.prepareStatement("INSERT INTO EXPORT_SELECTED103 VALUES(?,?,?)")){insert.setInt(1,1);insert.setString(2,"猫😀".repeat(1000));insert.setBytes(3,new byte[]{0,(byte)255,(byte)128});check(insert.executeUpdate()==1,"selected export seed");}
                statement.execute("CREATE VIEW EXPORT_VIEW103 AS SELECT TXT,RAW,AMOUNT,STAMP FROM EXPORT103");
                StringBuilder ddl=new StringBuilder("CREATE TABLE EXPORT_LIMIT103 (ID INTEGER PRIMARY KEY");
                StringJoiner marks=new StringJoiner(",");marks.add("?");
                for(int i=0;i<16;i++){ddl.append(",B").append(i).append(" BLOB SUB_TYPE BINARY");marks.add("?");}
                ddl.append(",EXTRA BLOB SUB_TYPE BINARY)");marks.add("?");statement.execute(ddl.toString());
                try(PreparedStatement insert=connection.prepareStatement("INSERT INTO EXPORT_LIMIT103 VALUES("+marks+")")){
                    insert.setInt(1,1);for(int i=0;i<16;i++)insert.setBytes(i+2,payload());insert.setBytes(18,new byte[]{1});check(insert.executeUpdate()==1,"export 16MiB row");
                    insert.setInt(1,2);insert.setBytes(2,Arrays.copyOf(payload(),1048577));for(int i=1;i<16;i++)insert.setNull(i+2,Types.BLOB);insert.setNull(18,Types.BLOB);check(insert.executeUpdate()==1,"export field excess");
                }
                statement.execute("CREATE TABLE EXPORT_SNAPSHOT103 (ID INTEGER PRIMARY KEY, VALUE_TEXT VARCHAR(100) CHARACTER SET UTF8)");
                for(int i=1;i<=4;i++)statement.execute("INSERT INTO EXPORT_SNAPSHOT103 VALUES("+i+",'original')");
                statement.execute("CREATE TABLE \"SQL Types104\" (\"id\" BIGINT GENERATED ALWAYS AS IDENTITY (START WITH 104 INCREMENT BY 3) PRIMARY KEY, \"wide\" INT128, \"precise\" NUMERIC(38,8), \"d16\" DECFLOAT(16), \"d34\" DECFLOAT(34), \"f32\" FLOAT, \"f64\" DOUBLE PRECISION, \"day\" DATE, \"time\" TIME, \"stamp\" TIMESTAMP, \"zone\" TIMESTAMP WITH TIME ZONE, \"raw\" VARBINARY(8), \"say\"\"猫\" VARCHAR(32) CHARACTER SET UTF8, \"computed\" COMPUTED BY (\"id\"+2))");
                statement.execute("INSERT INTO \"SQL Types104\" (\"wide\",\"precise\",\"d16\",\"d34\",\"f32\",\"f64\",\"day\",\"time\",\"stamp\",\"zone\",\"raw\",\"say\"\"猫\") VALUES (170141183460469231731687303715884105727,CAST('-123456789012345678901234567890.12345678' AS NUMERIC(38,8)),CAST('1.234567890123456E+300' AS DECFLOAT(16)),CAST('-1.234567890123456789012345678901234E-300' AS DECFLOAT(34)),CAST('1.25' AS FLOAT),CAST('-1.7976931348623157E+308' AS DOUBLE PRECISION),DATE '2024-02-29',TIME '23:59:59.9999',TIMESTAMP '2024-02-29 12:34:56.7891',TIMESTAMP '2024-02-29 12:34:56.7891 Asia/Shanghai',X'00FF80','猫''--')");
                statement.execute("CREATE DOMAIN \"COMPUTED BY GENERATED ALWAYS AS IDENTITY\" AS VARCHAR(32) CHARACTER SET UTF8 DEFAULT 'wrong omission'");
                statement.execute("CREATE TABLE SQL_DEFAULT104 (ID BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, TXT VARCHAR(32) CHARACTER SET UTF8, DOMAIN_TEXT \"COMPUTED BY GENERATED ALWAYS AS IDENTITY\")");
                statement.execute("INSERT INTO SQL_DEFAULT104 VALUES(987,'explicit','original domain value')");
                statement.execute("INSERT INTO SQL_DEFAULT104(TXT) VALUES('generated')");
                statement.execute("CREATE TABLE SQL_OVER104(B0 BLOB SUB_TYPE BINARY,B1 BLOB SUB_TYPE BINARY,B2 BLOB SUB_TYPE BINARY,B3 BLOB SUB_TYPE BINARY)");
                statement.execute("INSERT INTO SQL_OVER104 SELECT B0,B1,B2,B3 FROM EXPORT_LIMIT103 WHERE ID=1");
                statement.execute("CREATE TABLE UNKEYED105(LABEL VARCHAR(32) CHARACTER SET UTF8, RAW BLOB SUB_TYPE BINARY, TXT BLOB SUB_TYPE TEXT CHARACTER SET UTF8)");
                try(PreparedStatement insert=connection.prepareStatement("INSERT INTO UNKEYED105 VALUES(?,?,?)")) {
                    insert.setString(1,"duplicate");insert.setBytes(2,payload());insert.setString(3,"猫😀\u0000'--".repeat(8192));
                    check(insert.executeUpdate()==1,"unkeyed duplicate1");insert.setBytes(2,payload());insert.setString(3,"猫😀\u0000'--".repeat(8192));check(insert.executeUpdate()==1,"unkeyed duplicate2");
                    insert.setString(1,"third");insert.setBytes(2,payload());insert.setString(3,"猫😀\u0000'--".repeat(8192));check(insert.executeUpdate()==1,"unkeyed third");
                    insert.setString(1,"empty");insert.setBytes(2,new byte[0]);insert.setString(3,"");check(insert.executeUpdate()==1,"unkeyed empty");
                    insert.setString(1,"null");insert.setNull(2,Types.BLOB);insert.setNull(3,Types.CLOB);check(insert.executeUpdate()==1,"unkeyed null");
                }
                statement.execute("CREATE TABLE UNKEYED_UI105(LABEL VARCHAR(32) CHARACTER SET UTF8, RAW BLOB SUB_TYPE BINARY, TXT BLOB SUB_TYPE TEXT CHARACTER SET UTF8)");
                statement.execute("INSERT INTO UNKEYED_UI105 SELECT * FROM UNKEYED105");
                statement.execute("CREATE VIEW UNKEYED_VIEW105 AS SELECT LABEL,RAW,TXT FROM UNKEYED105");
                statement.execute("CREATE TABLE DOMAIN_KEY105(NAME \"COMPUTED BY GENERATED ALWAYS AS IDENTITY\" NOT NULL PRIMARY KEY, TXT VARCHAR(32))");
                statement.execute("INSERT INTO DOMAIN_KEY105 VALUES('original domain key','original')");
                System.out.println("seed=passed");
            } else if (args[0].equals("verify105")) {
                java.nio.file.Path directory=java.nio.file.Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
                try(ResultSet r=statement.executeQuery("SELECT RAW,TXT FROM UNKEYED105 WHERE LABEL='duplicate'")){
                    check(r.next(),"unkeyed remaining original duplicate");
                    for(int row=0;row<3;row++) {
                        check(Arrays.equals(r.getBytes(1),java.nio.file.Files.readAllBytes(directory.resolve("unkeyed105-"+row+"-1.bin"))),"unkeyed original complete binary");
                        check(Arrays.equals(r.getString(2).getBytes(java.nio.charset.StandardCharsets.UTF_8),java.nio.file.Files.readAllBytes(directory.resolve("unkeyed105-"+row+"-2.bin"))),"unkeyed original complete text");
                    }
                    check(r.next()&&!r.next(),"same-value duplicate replacement count");
                }
                try(ResultSet r=statement.executeQuery("SELECT TXT FROM DOMAIN_KEY105 WHERE NAME='original domain key'")){check(r.next()&&r.getString(1).equals("verified domain key")&&!r.next(),"native domain key update");}
                System.out.println("unkeyed105_independent_original_full_bytes=passed");
            } else if (args[0].equals("replay105")) {
                try(Connection target=DriverManager.getConnection(System.getenv("NYADB_FIREBIRD_REPLAY_JDBC_URL"),props);Statement write=target.createStatement()){
                    // Compare replay against the independent original seed copy,
                    // since the source was intentionally changed after export.
                    Map<List<String>,Integer> before=unkeyedRows(target);
                    write.executeUpdate("DELETE FROM UNKEYED_UI105");
                    try(var lines=java.nio.file.Files.newBufferedReader(java.nio.file.Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"),"grid-unkeyed105.sql"))){String sql;int count=0;while((sql=lines.readLine())!=null){check(sql.endsWith(";"),"unkeyed complete INSERT");check(write.executeUpdate(sql.substring(0,sql.length()-1))==1,"unkeyed replay row");count++;}check(count==5,"unkeyed SQL cardinality");}
                    check(before.equals(unkeyedRows(target)),"unkeyed replay native bytes and duplicate multiplicity");
                }
                System.out.println("unkeyed105_independent_SQL_bytes_duplicates=passed");
            } else if (args[0].equals("replay104")) {
                replay104(connection, props, args.length > 1 && args[1].equals("grid"));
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
                java.nio.file.Path exportDir=java.nio.file.Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
                try(ResultSet r=statement.executeQuery("SELECT ID,RAW,TXT,AMOUNT,FLAG,CAST(STAMP AS VARCHAR(128)) FROM EXPORT103 ORDER BY ID")) {
                    while(r.next()) {
                        int id=r.getInt(1);
                        for(int col=2;col<=6;col++) {
                            byte[] expected=col==2?r.getBytes(col):r.getString(col)==null?null:r.getString(col).getBytes(java.nio.charset.StandardCharsets.UTF_8);
                            if(col==5 && expected!=null)expected=r.getBoolean(col)?"true".getBytes():"false".getBytes();
                            java.nio.file.Path file=exportDir.resolve("export103-"+id+"-"+col+".bin");
                            check(expected==null?!java.nio.file.Files.exists(file):Arrays.equals(java.nio.file.Files.readAllBytes(file),expected),"independent exported bytes "+id+"/"+col);
                        }
                    }
                }
                try(ResultSet r=statement.executeQuery("SELECT VALUE_TEXT FROM EXPORT_SNAPSHOT103 WHERE ID=4")){check(r.next()&&r.getString(1).equals("changed"),"export snapshot concurrent commit");}
                System.out.println("independent_full_export_bytes_decimal_null_empty_timezone=passed");
                System.out.println("independent_edit_bytes_atomicity_conflict_cancellation_unknown_commit=passed");
                System.out.println("independent_values_legacy_bytes_transactions=passed");
            }
        }
    }
    static Map<List<String>,Integer> unkeyedRows(Connection connection) throws Exception {
        Map<List<String>,Integer> rows=new HashMap<>();
        try(Statement read=connection.createStatement();ResultSet r=read.executeQuery("SELECT LABEL,RAW,TXT FROM UNKEYED_UI105")) {
            while(r.next()){byte[] raw=r.getBytes(2);List<String> row=Arrays.asList(r.getString(1),raw==null?null:Base64.getEncoder().encodeToString(raw),r.getString(3));rows.merge(row,1,Integer::sum);}
        }
        return rows;
    }
    static String quote(String name) { return "\""+name.replace("\"","\"\"")+"\""; }
    static void replay104(Connection source, Properties props, boolean grid) throws Exception {
        String targetURL=System.getenv("NYADB_FIREBIRD_REPLAY_JDBC_URL");
        check(targetURL!=null&&!targetURL.equals(System.getenv("NYADB_FIREBIRD_JDBC_URL")),"independent replay attachment");
        java.nio.file.Path directory=java.nio.file.Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
        String[] tables=grid?new String[]{"EXPORT103","SQL Types104","SQL_DEFAULT104"}:new String[]{"EXPORT103","SQL Types104","SQL_DEFAULT104","SQL_BOUND104"};
        try(Connection target=DriverManager.getConnection(targetURL,props)) {
            for(int i=0;i<tables.length;i++) {
                String table=quote(tables[i]);
                if(i==3){try(Statement ddl=target.createStatement()){ddl.execute("CREATE TABLE SQL_BOUND104(B0 BLOB SUB_TYPE BINARY,B1 BLOB SUB_TYPE BINARY,B2 BLOB SUB_TYPE BINARY,B3 BLOB SUB_TYPE BINARY,FLAG BOOLEAN)");}}
                try(Statement clear=target.createStatement()){clear.executeUpdate("DELETE FROM "+table);}
                int inserted=0;
                try(var lines=java.nio.file.Files.newBufferedReader(directory.resolve((grid?"grid":"service")+"-sql104-"+i+".sql"));Statement write=target.createStatement()) {
                    String sql;
                    while((sql=lines.readLine())!=null) {
                        check(sql.startsWith("INSERT INTO "+table+"(")&&sql.endsWith(";"),"one original INSERT per record");
                        check(write.executeUpdate(sql.substring(0,sql.length()-1))==1,"exact replay write");inserted++;
                    }
                }
                int checked=0;
                try(Statement a=source.createStatement();Statement b=target.createStatement();ResultSet want=a.executeQuery("SELECT * FROM "+table+(i==3?"":" ORDER BY 1"));ResultSet got=b.executeQuery("SELECT * FROM "+table+(i==3?"":" ORDER BY 1"))) {
                    ResultSetMetaData metadata=want.getMetaData();
                    while(want.next()) {
                        check(got.next(),"missing replayed row");checked++;
                        for(int col=1;col<=metadata.getColumnCount();col++) {
                            // Unchanged Jaybird reads, independent of NyaDB decoding/serialization.
                            int type=metadata.getColumnType(col);
                            boolean same;
                            if(type==Types.BLOB||type==Types.BINARY||type==Types.VARBINARY||type==Types.LONGVARBINARY) same=Arrays.equals(want.getBytes(col),got.getBytes(col));
                            else if(type==Types.FLOAT||type==Types.REAL||type==Types.DOUBLE) {
                                long x=Double.doubleToRawLongBits(want.getDouble(col));boolean xNull=want.wasNull();
                                long y=Double.doubleToRawLongBits(got.getDouble(col));boolean yNull=got.wasNull();
                                same=xNull==yNull&&x==y;
                            } else same=Objects.equals(want.getString(col),got.getString(col));
                            check(same,"replay bytes/types "+tables[i]+"."+metadata.getColumnName(col));
                        }
                    }
                    check(!got.next()&&checked==inserted&&inserted>0,"exact replay cardinality");
                }
                System.out.println("replay104="+tables[i]+" rows="+checked+" independent_bytes=passed");
            }
        }
    }

}
