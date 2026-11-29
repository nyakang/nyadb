import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.*;
import java.util.*;

/** Compare full native comments and column order after sparse-table reconstruction. */
public final class FirebirdTableCommentsReadback {
    static void check(boolean ok,String message){if(!ok)throw new IllegalStateException(message);}
    static List<List<String>> rows(Connection c,String sql)throws Exception{
        List<List<String>> values=new ArrayList<>();
        try(Statement s=c.createStatement();ResultSet r=s.executeQuery(sql)){
            while(r.next()){List<String> row=new ArrayList<>();for(int i=1;i<=r.getMetaData().getColumnCount();i++)row.add(r.getString(i));values.add(row);}
        }
        return values;
    }
    static void compare(Connection a,Connection b,String sql,String message)throws Exception{
        check(rows(a,sql).equals(rows(b,sql)),message);
    }
    public static void main(String[] args)throws Exception{
        Properties properties=new Properties();properties.setProperty("user","SYSDBA");properties.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
        Path directory=Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
        String source=System.getenv("NYADB_FIREBIRD_JDBC_URL"),replay=System.getenv("NYADB_FIREBIRD_COMMENT_REPLAY_JDBC_URL");check(replay!=null&&!replay.equals(source),"separate comment replay database");
        try(Connection a=DriverManager.getConnection(source,properties);Connection b=DriverManager.getConnection(replay,properties);Statement write=b.createStatement()){
            List<String> files=Files.readAllLines(directory.resolve("comment114.files"));check(files.size()==7,"seven unchanged creation/comment statements");
            for(String file:files)write.execute(Files.readString(directory.resolve(file)));
            compare(a,b,"SELECT RDB$RELATION_NAME,RDB$DESCRIPTION,RDB$VIEW_SOURCE FROM RDB$RELATIONS WHERE RDB$RELATION_NAME IN (' Table114',' View114') ORDER BY RDB$RELATION_NAME","complete original relation comments and view query");
            compare(a,b,"SELECT RF.RDB$RELATION_NAME,RF.RDB$FIELD_NAME,RF.RDB$DESCRIPTION,RF.RDB$DEFAULT_SOURCE,F.RDB$FIELD_TYPE,F.RDB$CHARACTER_LENGTH,F.RDB$CHARACTER_SET_ID FROM RDB$RELATION_FIELDS RF JOIN RDB$FIELDS F ON F.RDB$FIELD_NAME=RF.RDB$FIELD_SOURCE WHERE RF.RDB$RELATION_NAME IN (' Table114',' View114') ORDER BY RF.RDB$RELATION_NAME,RF.RDB$FIELD_POSITION","complete field comments and logical column order after gap compaction");
            write.executeUpdate("INSERT INTO \" Table114\"(\"ID\",\" '猫\"\".114\") VALUES(1,'猫')");
            compare(a,b,"SELECT * FROM \" Table114\"","native table column order/default/data");
            compare(a,b,"SELECT * FROM \" View114\"","native view column order/data");
            try(Statement left=a.createStatement()){
                left.execute("COMMENT ON COLUMN \" Table114\".\"Value\" IS NULL");
                write.execute("COMMENT ON COLUMN \" Table114\".\"Value\" IS NULL");
                compare(a,b,"SELECT RDB$DESCRIPTION FROM RDB$RELATION_FIELDS WHERE RDB$RELATION_NAME=' Table114' AND RDB$FIELD_NAME='Value'","native comment removal");
            }
        }
        System.out.println("comment114_independent_seven_statements_full_comment_bytes_sparse_column_order_defaults_and_view_behavior=passed");
    }
}
