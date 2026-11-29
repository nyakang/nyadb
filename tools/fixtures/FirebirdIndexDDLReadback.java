import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.*;
import java.util.*;

/** Independent replay of complete index statements, catalog and actual behavior. */
public final class FirebirdIndexDDLReadback {
    static void check(boolean ok,String message){if(!ok)throw new IllegalStateException(message);}
    static List<List<String>> rows(Connection c,String sql)throws Exception{
        List<List<String>> values=new ArrayList<>();
        try(Statement s=c.createStatement();ResultSet r=s.executeQuery(sql)){
            while(r.next()){List<String> row=new ArrayList<>();for(int i=1;i<=r.getMetaData().getColumnCount();i++)row.add(r.getString(i));values.add(row);}
        }
        return values;
    }
    static void compare(Connection a,Connection b,String sql,String message)throws Exception{
        List<List<String>> x=rows(a,sql),y=rows(b,sql);check(x.equals(y),message+"\noriginal="+x+"\nreplay="+y);
    }
    static String reject(Connection c,String sql)throws Exception{
        try(Statement s=c.createStatement()){
            try{s.execute(sql);}catch(SQLException e){check("23000".equals(e.getSQLState()),"unexpected constraint error "+e.getSQLState()+"/"+e.getErrorCode());return e.getSQLState()+"/"+e.getErrorCode();}
        }
        throw new IllegalStateException("unique index did not enforce original rule");
    }
    static List<String> behavior(Connection c)throws Exception{
        List<String> receipts=new ArrayList<>();
        try(Statement s=c.createStatement()){
            s.executeUpdate("INSERT INTO \" Table113\" VALUES (1,1,'Alpha',1,8)");
            s.executeUpdate("INSERT INTO \" Table113\" VALUES (2,-1,'ALPHA',2,8)");
            receipts.add(reject(c,"INSERT INTO \" Table113\" VALUES(3,2,'alpha',3,9)"));
            receipts.add(reject(c,"INSERT INTO \" Table113\" VALUES(3,-1,'ALPHA',3,9)"));
            s.executeUpdate("INSERT INTO \" Table113\" VALUES (3,NULL,'Alpha',3,9)");
            s.executeUpdate("INSERT INTO \" Table113\" VALUES (4,4,NULL,4,9)");
            s.executeUpdate("INSERT INTO \" Table113\" VALUES (5,5,NULL,5,9)");
            check(rows(c,"SELECT \"ID\" FROM \" Table113\" WHERE \"A\"+1=2 PLAN (\" Table113\" INDEX (\"Expression113\"))").equals(List.of(List.of("1"))),"native expression index query");
            check(rows(c,"SELECT \"ID\" FROM \" Table113\" WHERE \"A\">0 PLAN (\" Table113\" INDEX (\"Partial113\")) ORDER BY \"ID\"").equals(List.of(List.of("1"),List.of("4"),List.of("5"))),"native partial index query");
            check(rows(c,"SELECT \"ID\" FROM \" Table113\" WHERE UPPER(\"B\")='ALPHA' AND \"A\">0 PLAN (\" Table113\" INDEX (\"Combined113\"))").equals(List.of(List.of("1"))),"native combined index query");
            try{s.executeQuery("SELECT \"ID\" FROM \" Table113\" WHERE \"B\"='Alpha' PLAN (\" Table113\" INDEX (\"Inactive113\"))");throw new IllegalStateException("inactive index used in plan");}catch(SQLException e){receipts.add(e.getSQLState()+"/"+e.getErrorCode());}
            s.executeUpdate("DELETE FROM \" Table113\" WHERE \"ID\" IN (2,4,5)");
            s.execute("ALTER INDEX \"InactiveUnique113\" ACTIVE");
            receipts.add(reject(c,"INSERT INTO \" Table113\" VALUES(6,6,'Six',6,8)"));
        }
        return receipts;
    }
    public static void main(String[] args)throws Exception{
        Properties properties=new Properties();properties.setProperty("user","SYSDBA");properties.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
        Path directory=Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
        String source=System.getenv("NYADB_FIREBIRD_JDBC_URL"),replay=System.getenv("NYADB_FIREBIRD_INDEX_REPLAY_JDBC_URL");check(replay!=null&&!replay.equals(source),"separate replay database required");
        try(Connection a=DriverManager.getConnection(source,properties);Connection b=DriverManager.getConnection(replay,properties);Statement write=b.createStatement()){
            write.execute("CREATE TABLE \" Table113\"(\"ID\" INTEGER CONSTRAINT \"PK113\" PRIMARY KEY,\"A\" INTEGER,\"B\" VARCHAR(40) CHARACTER SET UTF8,\"C\" INTEGER,\"Off\" INTEGER,CONSTRAINT \"UQ113\" UNIQUE(\"C\"))");
            List<String> files=Files.readAllLines(directory.resolve("index113.files"));check(files.size()==13,"all unchanged index statements required");
            for(String file:files)write.execute(Files.readString(directory.resolve(file)));
            compare(a,b,"SELECT I.RDB$INDEX_NAME,I.RDB$RELATION_NAME,I.RDB$UNIQUE_FLAG,I.RDB$INDEX_TYPE,I.RDB$INDEX_INACTIVE,I.RDB$SEGMENT_COUNT,I.RDB$EXPRESSION_SOURCE,I.RDB$CONDITION_SOURCE,I.RDB$DESCRIPTION,RC.RDB$CONSTRAINT_NAME,RC.RDB$CONSTRAINT_TYPE FROM RDB$INDICES I LEFT JOIN RDB$RELATION_CONSTRAINTS RC ON RC.RDB$INDEX_NAME=I.RDB$INDEX_NAME WHERE I.RDB$RELATION_NAME=' Table113' ORDER BY I.RDB$INDEX_NAME","original full index catalogs");
            compare(a,b,"SELECT S.RDB$INDEX_NAME,S.RDB$FIELD_NAME,S.RDB$FIELD_POSITION FROM RDB$INDEX_SEGMENTS S JOIN RDB$INDICES I ON I.RDB$INDEX_NAME=S.RDB$INDEX_NAME WHERE I.RDB$RELATION_NAME=' Table113' ORDER BY S.RDB$INDEX_NAME,S.RDB$FIELD_POSITION","exact index key order");
            check(behavior(a).equals(behavior(b)),"native index failures differ after replay");
        }
        System.out.println("index113_independent_13_statements_full_catalog_sources_comments_unique_partial_expression_and_inactive_behavior=passed");
    }
}
