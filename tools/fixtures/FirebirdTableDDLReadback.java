import java.nio.file.Files;
import java.nio.file.Path;
import java.sql.*;
import java.util.*;

/** Independent native table creation, catalog and behavior comparison. */
public final class FirebirdTableDDLReadback {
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
    static void compare(Connection a,Connection b,String sql,String message)throws Exception{
        List<List<String>> before=rows(a,sql),after=rows(b,sql);check(before.equals(after),message+"\noriginal="+before+"\nreplay="+after);
    }
    static String rejected(Connection c,String sql)throws Exception{
        try(Statement write=c.createStatement()){
            try{write.executeUpdate(sql);}catch(SQLException e){check("23000".equals(e.getSQLState()),"unexpected native constraint failure "+e.getSQLState()+"/"+e.getErrorCode());return e.getSQLState()+"/"+e.getErrorCode();}
        }
        throw new IllegalStateException("native constraint not enforced");
    }
    static List<String> behavior(Connection c,String url,Properties properties)throws Exception{
        List<String> failures=new ArrayList<>();
        try(Statement write=c.createStatement()){
            write.executeUpdate("INSERT INTO \" Parent112\" VALUES (1)");
            write.executeUpdate("INSERT INTO \" Table112\"(\"PID\") VALUES (1)");
            check(rows(c,"SELECT \"ID\",\" Domain\",\"Inherited\",\"Explicit\",\"Nullable\",\"Computed\",\"TypedComputed\" FROM \" Table112\"").equals(List.of(Arrays.asList("-12","value","猫","1",null,"2","3"))),"identity/domain/default/computed values");
            failures.add(rejected(c,"INSERT INTO \" Table112\"(\"Explicit\") VALUES (1)"));
            failures.add(rejected(c,"INSERT INTO \" Table112\"(\"ID\",\"Explicit\") VALUES (-12,20)"));
            failures.add(rejected(c,"INSERT INTO \" Table112\"(\"Explicit\") VALUES (-1)"));
            failures.add(rejected(c,"INSERT INTO \" Table112\"(\"Explicit\") VALUES (NULL)"));
            failures.add(rejected(c,"INSERT INTO \" Table112\"(\"Explicit\",\"Inherited\") VALUES (2,'')"));
            failures.add(rejected(c,"INSERT INTO \" Table112\"(\"Explicit\",\"Inherited\") VALUES (2,NULL)"));
            failures.add(rejected(c,"INSERT INTO \" Table112\"(\"Explicit\",\"PID\") VALUES (2,99)"));
            write.executeUpdate("UPDATE \" Parent112\" SET \"ID\"=2 WHERE \"ID\"=1");
            check("2".equals(scalar(c,"SELECT \"PID\" FROM \" Table112\"")),"foreign update cascade");
            write.executeUpdate("DELETE FROM \" Parent112\" WHERE \"ID\"=2");
            check(scalar(c,"SELECT \"PID\" FROM \" Table112\"")==null,"foreign delete set null");
            write.executeUpdate("INSERT INTO \" '猫\"\".112\" DEFAULT VALUES");
            write.executeUpdate("INSERT INTO \" '猫\"\".112\" DEFAULT VALUES");
            check(rows(c,"SELECT \"ID\",\"empty\" FROM \" '猫\"\".112\" ORDER BY \"ID\"").equals(List.of(List.of("7",""),List.of("9",""))),"always identity/empty default");
            write.executeUpdate("INSERT INTO \"Implicit112\" VALUES(1,2,3)");
            failures.add(rejected(c,"INSERT INTO \"Implicit112\" VALUES(2,NULL,4)"));
            failures.add(rejected(c,"INSERT INTO \"Implicit112\" VALUES(2,0,4)"));
            failures.add(rejected(c,"INSERT INTO \"Implicit112\" VALUES(2,2,3)"));
        }
        c.setAutoCommit(false);
        try(Statement write=c.createStatement()){
            write.executeUpdate("INSERT INTO \"Delete112\" VALUES(1)");write.executeUpdate("INSERT INTO \"Preserve112\" VALUES(1)");
            check("1".equals(scalar(c,"SELECT COUNT(*) FROM \"Delete112\"")),"temporary rows before commit");c.commit();
            check("0".equals(scalar(c,"SELECT COUNT(*) FROM \"Delete112\"")),"ON COMMIT DELETE rows");
            check("1".equals(scalar(c,"SELECT COUNT(*) FROM \"Preserve112\"")),"ON COMMIT PRESERVE rows");c.commit();
            try(Connection other=DriverManager.getConnection(url,properties)){
                check("0".equals(scalar(other,"SELECT COUNT(*) FROM \"Preserve112\"")),"temporary rows scoped to original attachment");
            }
        }finally{c.rollback();c.setAutoCommit(true);}
        return failures;
    }
    public static void main(String[] args)throws Exception{
        Properties properties=new Properties();properties.setProperty("user","SYSDBA");properties.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
        Path directory=Path.of(System.getenv("NYADB_FIREBIRD_EXPORT_DIRECTORY"));
        String sourceURL=System.getenv("NYADB_FIREBIRD_JDBC_URL"),targetURL=System.getenv("NYADB_FIREBIRD_TABLE_REPLAY_JDBC_URL");check(targetURL!=null && !targetURL.equals(sourceURL),"separate table replay database");
        String[] names={" Parent112"," Table112","Array112","Delete112","Preserve112","Implicit112","Types112"," '猫\".112"};
        try(Connection original=DriverManager.getConnection(sourceURL,properties);Connection target=DriverManager.getConnection(targetURL,properties);Statement write=target.createStatement()){
            write.execute("CREATE DOMAIN \" Domain112\" AS VARCHAR(10) CHARACTER SET UTF8 DEFAULT '猫' NOT NULL CHECK (CHAR_LENGTH(VALUE)>0) COLLATE UNICODE_CI_AI");
            for(int i=0;i<names.length;i++){
                write.execute(Files.readString(directory.resolve("table112-"+i+".sql")));
                String table=literal(names[i]);
                compare(original,target,"SELECT RDB$RELATION_NAME,RDB$RELATION_TYPE,RDB$SQL_SECURITY FROM RDB$RELATIONS WHERE RDB$RELATION_NAME="+table,"relation identity/type/security "+names[i]);
                compare(original,target,"SELECT RF.RDB$FIELD_NAME,RF.RDB$FIELD_POSITION,CASE WHEN RF.RDB$FIELD_SOURCE STARTING WITH 'RDB$' THEN '<generated>' ELSE RF.RDB$FIELD_SOURCE END,RF.RDB$NULL_FLAG,RF.RDB$DEFAULT_SOURCE,F.RDB$NULL_FLAG,F.RDB$DEFAULT_SOURCE,F.RDB$VALIDATION_SOURCE,F.RDB$FIELD_TYPE,F.RDB$FIELD_SUB_TYPE,F.RDB$FIELD_PRECISION,F.RDB$FIELD_SCALE,F.RDB$FIELD_LENGTH,F.RDB$SEGMENT_LENGTH,F.RDB$CHARACTER_LENGTH,F.RDB$CHARACTER_SET_ID,COALESCE(RF.RDB$COLLATION_ID,F.RDB$COLLATION_ID),F.RDB$COMPUTED_SOURCE,F.RDB$DIMENSIONS,RF.RDB$IDENTITY_TYPE,G.RDB$INITIAL_VALUE,G.RDB$GENERATOR_INCREMENT FROM RDB$RELATION_FIELDS RF JOIN RDB$FIELDS F ON F.RDB$FIELD_NAME=RF.RDB$FIELD_SOURCE LEFT JOIN RDB$GENERATORS G ON G.RDB$GENERATOR_NAME=RF.RDB$GENERATOR_NAME WHERE RF.RDB$RELATION_NAME="+table+" ORDER BY RF.RDB$FIELD_POSITION","column/domain/default/computed/identity metadata "+names[i]);
                compare(original,target,"SELECT RC.RDB$CONSTRAINT_NAME,RC.RDB$CONSTRAINT_TYPE,RC.RDB$INDEX_NAME,I.RDB$INDEX_TYPE,I.RDB$INDEX_INACTIVE,RC.RDB$DEFERRABLE,RC.RDB$INITIALLY_DEFERRED FROM RDB$RELATION_CONSTRAINTS RC LEFT JOIN RDB$INDICES I ON I.RDB$INDEX_NAME=RC.RDB$INDEX_NAME WHERE RC.RDB$RELATION_NAME="+table+" ORDER BY RC.RDB$CONSTRAINT_NAME","constraint/backing-index identities "+names[i]);
                compare(original,target,"SELECT RC.RDB$CONSTRAINT_NAME,S.RDB$FIELD_NAME,S.RDB$FIELD_POSITION FROM RDB$RELATION_CONSTRAINTS RC JOIN RDB$INDEX_SEGMENTS S ON S.RDB$INDEX_NAME=RC.RDB$INDEX_NAME WHERE RC.RDB$RELATION_NAME="+table+" ORDER BY RC.RDB$CONSTRAINT_NAME,S.RDB$FIELD_POSITION","exact constraint column order "+names[i]);
                compare(original,target,"SELECT RC.RDB$CONSTRAINT_NAME,REF.RDB$CONST_NAME_UQ,REF.RDB$MATCH_OPTION,REF.RDB$UPDATE_RULE,REF.RDB$DELETE_RULE FROM RDB$RELATION_CONSTRAINTS RC JOIN RDB$REF_CONSTRAINTS REF ON REF.RDB$CONSTRAINT_NAME=RC.RDB$CONSTRAINT_NAME WHERE RC.RDB$RELATION_NAME="+table+" ORDER BY RC.RDB$CONSTRAINT_NAME","foreign target/actions "+names[i]);
                compare(original,target,"SELECT RC.RDB$CONSTRAINT_NAME,CC.RDB$TRIGGER_NAME FROM RDB$RELATION_CONSTRAINTS RC JOIN RDB$CHECK_CONSTRAINTS CC ON CC.RDB$CONSTRAINT_NAME=RC.RDB$CONSTRAINT_NAME WHERE RC.RDB$RELATION_NAME="+table+" AND RC.RDB$CONSTRAINT_TYPE='NOT NULL' ORDER BY RC.RDB$CONSTRAINT_NAME","named NOT NULL association "+names[i]);
                compare(original,target,"SELECT RC.RDB$CONSTRAINT_NAME,T.RDB$TRIGGER_TYPE,T.RDB$TRIGGER_SOURCE FROM RDB$RELATION_CONSTRAINTS RC JOIN RDB$CHECK_CONSTRAINTS CC ON CC.RDB$CONSTRAINT_NAME=RC.RDB$CONSTRAINT_NAME JOIN RDB$TRIGGERS T ON T.RDB$TRIGGER_NAME=CC.RDB$TRIGGER_NAME WHERE RC.RDB$RELATION_NAME="+table+" AND RC.RDB$CONSTRAINT_TYPE='CHECK' ORDER BY RC.RDB$CONSTRAINT_NAME,T.RDB$TRIGGER_TYPE","complete CHECK source "+names[i]);
                compare(original,target,"SELECT RF.RDB$FIELD_NAME,D.RDB$DIMENSION,D.RDB$LOWER_BOUND,D.RDB$UPPER_BOUND FROM RDB$RELATION_FIELDS RF JOIN RDB$FIELD_DIMENSIONS D ON D.RDB$FIELD_NAME=RF.RDB$FIELD_SOURCE WHERE RF.RDB$RELATION_NAME="+table+" ORDER BY RF.RDB$FIELD_POSITION,D.RDB$DIMENSION","ordered array bounds "+names[i]);
            }
            check(behavior(original,sourceURL,properties).equals(behavior(target,targetURL,properties)),"original native constraint error receipts differ after replay");
        }
        System.out.println("table112_independent_eight_CREATE_replays_native_catalog_defaults_identity_constraints_arrays_and_temporary_commit=passed");
    }
}
