import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.*;
import java.util.*;

/** Replay original named domains before their table, without fixture domain substitutes. */
public final class FirebirdDomainDDLReadback {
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
            try{s.execute(sql);}catch(SQLException e){check("23000".equals(e.getSQLState()),"unexpected native domain error "+e.getSQLState()+"/"+e.getErrorCode());return e.getSQLState()+"/"+e.getErrorCode();}
        }
        throw new IllegalStateException("native domain did not enforce original rule");
    }
    static List<String> behavior(Connection c)throws Exception{
        List<String> failures=new ArrayList<>();
        try(Statement s=c.createStatement()){
            s.executeUpdate("INSERT INTO \"DomainTable115\"(\"ID\") VALUES(1)");
            check(rows(c,"SELECT A,C,D,E,H,I,K,L FROM \"DomainTable115\"").equals(List.of(Arrays.asList("猫","1.2500","",null,"123456789012345678901234567890","1.25","7","override"))),"native domain defaults/overrides");
            failures.add(reject(c,"INSERT INTO \"DomainTable115\"(\"ID\",A) VALUES(2,NULL)"));
            failures.add(reject(c,"INSERT INTO \"DomainTable115\"(\"ID\",A) VALUES(2,'')"));
            failures.add(reject(c,"INSERT INTO \"DomainTable115\"(\"ID\",C) VALUES(2,-1)"));
            failures.add(reject(c,"INSERT INTO \"DomainTable115\"(\"ID\",K) VALUES(2,0)"));
            failures.add(reject(c,"INSERT INTO \"DomainTable115\"(\"ID\",K) VALUES(2,NULL)"));
            s.executeUpdate("UPDATE \"DomainTable115\" SET A='a',L='a' WHERE \"ID\"=1");
            check(rows(c,"SELECT COUNT(*) FROM \"DomainTable115\" WHERE A='A'").equals(List.of(List.of("1"))),"inherited case-insensitive collation");
            check(rows(c,"SELECT COUNT(*) FROM \"DomainTable115\" WHERE L='A'").equals(List.of(List.of("0"))),"explicit column collation override");
        }
        return failures;
    }
    public static void main(String[] args)throws Exception{
        Properties properties=new Properties();properties.setProperty("user","SYSDBA");properties.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
        Path directory=Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
        String source=System.getenv("NYADB_FIREBIRD_JDBC_URL"),replay=System.getenv("NYADB_FIREBIRD_DOMAIN_REPLAY_JDBC_URL");check(replay!=null&&!replay.equals(source),"separate domain replay database");
        try(Connection a=DriverManager.getConnection(source,properties);Connection b=DriverManager.getConnection(replay,properties);Statement write=b.createStatement()){
            List<String> files=Files.readAllLines(directory.resolve("domain115.files"));check(files.size()==14,"all domain/comment/table statements required");
            for(String file:files)write.execute(Files.readString(directory.resolve(file)));
            String names="(' Text115','Array115','Null115','Empty115','Numeric115','Binary115','Blob115','Int128115','Decfloat115','Timezone115',' ''猫\".115')";
            compare(a,b,"SELECT RDB$FIELD_NAME,RDB$FIELD_TYPE,RDB$FIELD_SUB_TYPE,RDB$FIELD_PRECISION,RDB$FIELD_SCALE,RDB$FIELD_LENGTH,RDB$CHARACTER_LENGTH,RDB$DIMENSIONS,RDB$SEGMENT_LENGTH,RDB$CHARACTER_SET_ID,RDB$COLLATION_ID,RDB$NULL_FLAG,RDB$DEFAULT_SOURCE,RDB$VALIDATION_SOURCE,RDB$DESCRIPTION FROM RDB$FIELDS WHERE RDB$FIELD_NAME IN "+names+" ORDER BY RDB$FIELD_NAME","complete native domain catalog/source/comment");
            compare(a,b,"SELECT RDB$FIELD_NAME,RDB$DIMENSION,RDB$LOWER_BOUND,RDB$UPPER_BOUND FROM RDB$FIELD_DIMENSIONS WHERE RDB$FIELD_NAME='Array115' ORDER BY RDB$DIMENSION","domain array bounds");
            compare(a,b,"SELECT RDB$FIELD_NAME,RDB$FIELD_POSITION,CASE WHEN RDB$FIELD_SOURCE STARTING WITH 'RDB$' THEN '<generated>' ELSE RDB$FIELD_SOURCE END,RDB$DEFAULT_SOURCE,RDB$NULL_FLAG,RDB$COLLATION_ID FROM RDB$RELATION_FIELDS WHERE RDB$RELATION_NAME='DomainTable115' ORDER BY RDB$FIELD_POSITION","original domain dependencies/column overrides");
            check(behavior(a).equals(behavior(b)),"native domain failures differ after replay");
        }
        System.out.println("domain115_independent_14_domain_comment_table_statements_full_catalog_defaults_checks_collation_and_dependencies=passed");
    }
}
