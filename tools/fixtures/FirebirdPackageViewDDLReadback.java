import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.*;
import java.util.*;

/** Independent native replay of complete package statements and view declarations. */
public final class FirebirdPackageViewDDLReadback {
    static void check(boolean ok,String message){if(!ok)throw new IllegalStateException(message);}
    static String literal(String text){return "'"+text.replace("'","''")+"'";}
    static List<List<String>> rows(Connection c,String sql)throws Exception{
        List<List<String>> result=new ArrayList<>();
        try(Statement s=c.createStatement();ResultSet r=s.executeQuery(sql)){
            while(r.next()){List<String> row=new ArrayList<>();for(int i=1;i<=r.getMetaData().getColumnCount();i++)row.add(r.getString(i));result.add(row);}
        }
        return result;
    }
    static String scalar(Connection c,String sql)throws Exception{
        List<List<String>> result=rows(c,sql);check(result.size()==1 && result.get(0).size()==1,"missing scalar");return result.get(0).get(0);
    }
    static void behavior(Connection c)throws Exception{
        check("4".equals(scalar(c,"SELECT \" Package111\".\"F\"() FROM RDB$DATABASE")),"package parameter default");
        check("7".equals(scalar(c,"SELECT * FROM \" Package111\".\"Q\"")),"package procedure body");
        check("9".equals(scalar(c,"SELECT \"P'猫\"\".111\".\"F\"() FROM RDB$DATABASE")),"quoted package identity");
        try(Statement write=c.createStatement()){
            write.executeUpdate("INSERT INTO \" View111\"(\" Alias111\",\" 文本111\") VALUES (1,'猫')");
            check("猫".equals(scalar(c,"SELECT \" Text\" FROM \" Table111\" WHERE \" ID\"=1")),"exact view aliases update original columns");
            for(String sql:new String[]{"INSERT INTO \" View111\" VALUES (-1,'bad')","UPDATE \" View111\" SET \" Alias111\"=-1 WHERE \" Alias111\"=1"}){
                try{write.executeUpdate(sql);throw new IllegalStateException("native view CHECK OPTION lost");}
                catch(SQLException e){check("23000".equals(e.getSQLState()) && e.getErrorCode()==335544558,"unexpected native view constraint error "+e.getSQLState()+"/"+e.getErrorCode());}
            }
            check("1".equals(scalar(c,"SELECT \" Value\" FROM \"LongView111\"")),"complete long view query");
            check("猫".equals(scalar(c,"SELECT \"Text\" FROM \"V'猫\"\".111\"")),"quoted view identity");
        }
    }
    public static void main(String[] args)throws Exception{
        Properties properties=new Properties();properties.setProperty("user","SYSDBA");properties.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
        Path directory=Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
        String sourceURL=System.getenv("NYADB_FIREBIRD_JDBC_URL"),targetURL=System.getenv("NYADB_FIREBIRD_REPLAY_JDBC_URL");check(targetURL!=null && !targetURL.equals(sourceURL),"separate replay database");
        List<String> files=Files.readAllLines(directory.resolve("package-view111.files"));check(files.size()==8,"all original creation statements");
        try(Connection original=DriverManager.getConnection(sourceURL,properties);Connection target=DriverManager.getConnection(targetURL,properties);Statement write=target.createStatement()){
            write.execute("CREATE TABLE \" Table111\"(\" ID\" INTEGER,\" Text\" VARCHAR(20) CHARACTER SET UTF8)");
            for(String file:files)write.execute(Files.readString(directory.resolve(file)));
            for(String name:new String[]{" Package111","HeaderOnly111","P'猫\".111"}){
                String sql="SELECT RDB$PACKAGE_NAME,RDB$PACKAGE_HEADER_SOURCE,RDB$PACKAGE_BODY_SOURCE,RDB$SQL_SECURITY FROM RDB$PACKAGES WHERE RDB$PACKAGE_NAME="+literal(name);
                List<List<String>> before=rows(original,sql);check(before.size()==1 && before.equals(rows(target,sql)),"full original package source/security "+name);
                for(String kind:new String[]{"FUNCTION","PROCEDURE"}){
                    sql="SELECT RDB$"+kind+"_NAME,RDB$"+kind+"_SOURCE,RDB$PRIVATE_FLAG FROM RDB$"+kind+"S WHERE RDB$PACKAGE_NAME="+literal(name)+" ORDER BY RDB$"+kind+"_NAME";
                    check(rows(original,sql).equals(rows(target,sql)),"original member identity/source "+name);
                }
            }
            for(String name:new String[]{" View111","V'猫\".111","LongView111"}){
                String sql="SELECT RDB$RELATION_NAME,RDB$VIEW_SOURCE,RDB$SQL_SECURITY FROM RDB$RELATIONS WHERE RDB$RELATION_NAME="+literal(name);
                List<List<String>> before=rows(original,sql);check(before.size()==1 && before.equals(rows(target,sql)),"complete original view query "+name);
                sql="SELECT RF.RDB$FIELD_NAME,RF.RDB$FIELD_POSITION,RF.RDB$BASE_FIELD,F.RDB$FIELD_TYPE,F.RDB$FIELD_SUB_TYPE,F.RDB$FIELD_LENGTH,F.RDB$CHARACTER_SET_ID FROM RDB$RELATION_FIELDS RF JOIN RDB$FIELDS F ON F.RDB$FIELD_NAME=RF.RDB$FIELD_SOURCE WHERE RF.RDB$RELATION_NAME="+literal(name)+" ORDER BY RF.RDB$FIELD_POSITION";
                check(rows(original,sql).equals(rows(target,sql)),"exact view output columns "+name);
            }
            behavior(original);behavior(target);
        }
        System.out.println("package_view111_independent_eight_creation_statements_full_sources_aliases_and_native_package_view_constraints=passed");
    }
}
