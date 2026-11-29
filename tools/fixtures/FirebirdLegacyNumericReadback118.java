import java.nio.file.*;
import java.sql.*;
import java.util.*;

/** Independently check the legacy scaled storage and replay an unchanged plain floating DDL. */
public final class FirebirdLegacyNumericReadback118 {
    static void check(boolean ok,String message){if(!ok)throw new IllegalStateException(message);}
    static List<List<String>> rows(Connection c,String sql)throws Exception{
        List<List<String>> out=new ArrayList<>();
        try(Statement s=c.createStatement();ResultSet r=s.executeQuery(sql)){
            while(r.next()){List<String> row=new ArrayList<>();for(int i=1;i<=r.getMetaData().getColumnCount();i++)row.add(r.getString(i));out.add(row);}
        }
        return out;
    }
    public static void main(String[] args)throws Exception{
        Properties p=new Properties();p.setProperty("user","SYSDBA");p.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
        String base=System.getenv("NYADB_FIREBIRD_JDBC_URL");
        String source=base.replace("/probe.fdb?","/dialect118.fdb?"),replay=base.replace("/probe.fdb?","/replay118.fdb?");
        check(!base.equals(source)&&!replay.equals(source),"separate original/replay paths required");
        Path directory=Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
        try(Connection a=DriverManager.getConnection(source,p);Connection b=DriverManager.getConnection(replay,p);Statement write=b.createStatement()){
            check(rows(a,"SELECT MON$SQL_DIALECT FROM MON$DATABASE").equals(List.of(List.of("1"))),"original database dialect");
            check(rows(b,"SELECT MON$SQL_DIALECT FROM MON$DATABASE").equals(List.of(List.of("3"))),"replay database dialect");
            String catalog="SELECT F.RDB$FIELD_TYPE,F.RDB$FIELD_SUB_TYPE,F.RDB$FIELD_PRECISION,F.RDB$FIELD_SCALE FROM RDB$RELATION_FIELDS R JOIN RDB$FIELDS F ON F.RDB$FIELD_NAME=R.RDB$FIELD_SOURCE WHERE R.RDB$RELATION_NAME='LEGACY118' AND R.RDB$FIELD_NAME IN ('N','D') ORDER BY R.RDB$FIELD_NAME";
            check(rows(a,catalog).equals(List.of(Arrays.asList("27",null,null,"-5"),Arrays.asList("27",null,null,"-2"))),"legacy native missing subtype/precision and retained scale");
            check(rows(a,"SELECT N,D,STAMP FROM LEGACY118").equals(List.of(List.of("123456789012.12","123456789012.12346","2026-11-29 12:34:56.7891"))),"original scaled values changed");
            try(Statement s=a.createStatement();ResultSet r=s.executeQuery("SELECT N,CAST(N AS DOUBLE PRECISION) FROM LEGACY118")){
                check(r.next()&&!r.getString(1).equals(r.getString(2)),"plain double substitution must expose the original semantic difference");
            }
            write.execute(Files.readString(directory.resolve("plain118.sql")));
            write.execute("INSERT INTO PLAIN118 VALUES(1.25,123456789012.123456789)");
            String plain="SELECT F.RDB$FIELD_TYPE,F.RDB$FIELD_SUB_TYPE,F.RDB$FIELD_PRECISION,F.RDB$FIELD_SCALE FROM RDB$RELATION_FIELDS R JOIN RDB$FIELDS F ON F.RDB$FIELD_NAME=R.RDB$FIELD_SOURCE WHERE R.RDB$RELATION_NAME='PLAIN118' ORDER BY R.RDB$FIELD_POSITION";
            check(rows(a,plain).equals(rows(b,plain)),"plain floating metadata changed on replay");
            check(rows(a,"SELECT F,D FROM PLAIN118").equals(rows(b,"SELECT F,D FROM PLAIN118")),"plain floating values changed on replay");
            p.setProperty("sqlDialect","1");
            try(Connection original=DriverManager.getConnection(source,p)){
                check(rows(original,"SELECT LEGACY_FUNCTION118(1.25) FROM RDB$DATABASE").equals(List.of(List.of("1.25000"))),"original function behavior lost");
                check(rows(original,"SELECT V FROM LEGACY_PROCEDURE118(1.25)").equals(List.of(List.of("1.25"))),"original procedure behavior lost");
            }
        }
        System.out.println("legacy118_independent_scaled_storage_missing_declaration_metadata_original_routines_and_plain_floating_replay=passed");
    }
}
