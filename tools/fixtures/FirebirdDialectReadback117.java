import java.sql.*;
import java.util.*;

/** Independent original Jaybird readback after dialect metadata acceptance. */
public final class FirebirdDialectReadback117 {
    static void check(boolean value,String message){if(!value)throw new IllegalStateException(message);}
    public static void main(String[] args)throws Exception {
        Properties props=new Properties();props.setProperty("user","SYSDBA");props.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
        String url=System.getenv("NYADB_FIREBIRD_JDBC_URL");
        try(Connection c=DriverManager.getConnection(url,props);Statement s=c.createStatement()) {
            try(ResultSet r=s.executeQuery("SELECT \"id\",\"text\",\"wide\",\"later\" FROM \" Dialect.Table117\"")) {
                check(r.next()&&r.getLong(1)==Long.MAX_VALUE&&r.getString(2).equals("original 猫")&&r.getBigDecimal(3).toPlainString().equals("123456789012345678901234567890.12345678")&&r.getObject(4)==null&&!r.next(),"original exact row changed");
            }
            try(ResultSet r=s.executeQuery("SELECT TXT FROM DIALECT_TX117 WHERE ID=1")){check(r.next()&&r.getString(1).equals("original")&&!r.next(),"workload rollback changed committed row");}
            try(ResultSet r=s.executeQuery("SELECT RDB$INITIAL_VALUE,RDB$GENERATOR_INCREMENT FROM RDB$GENERATORS WHERE RDB$GENERATOR_NAME=' Dialect.Seq117'")) {check(r.next()&&r.getLong(1)==9223372036854775805L&&r.getLong(2)==-7&&!r.next(),"native sequence settings rounded");}
            try(ResultSet r=c.getMetaData().getColumns(null,null," Dialect.Table117","%")) {
                int count=0;while(r.next()){count++;if(r.getString("COLUMN_NAME").equals("wide"))check(r.getInt("COLUMN_SIZE")==38&&r.getInt("DECIMAL_DIGITS")==8,"native precision changed");}check(count==4,"fresh original catalog columns");
            }
        }
        props.setProperty("sqlDialect","1");
        try(Connection c=DriverManager.getConnection(url,props);Statement s=c.createStatement();ResultSet r=s.executeQuery("SELECT \"literal\" FROM RDB$DATABASE")) {check(r.next()&&r.getString(1).equals("literal")&&!r.next(),"original driver dialect1 semantics changed");}
        System.out.println("dialect117_independent_original_exact_bytes_types_sequence_and_rollback=passed");
    }
}
