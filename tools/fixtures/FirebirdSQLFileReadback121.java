import java.sql.*;
import java.util.*;

/** Original Jaybird independently checks file effects and unexecuted suffixes. */
public final class FirebirdSQLFileReadback121 {
    static void check(boolean ok,String message){if(!ok)throw new IllegalStateException(message);}
    public static void main(String[] args)throws Exception {
        Properties p=new Properties();p.setProperty("user","SYSDBA");p.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
        try(Connection c=DriverManager.getConnection(System.getenv("NYADB_FIREBIRD_JDBC_URL"),p);Statement s=c.createStatement()) {
            if(args.length==1&&args[0].equals("lifecycle")) {
                try(ResultSet r=s.executeQuery("SELECT ID,TXT FROM FILE_LIFE121 ORDER BY ID")) {
                    check(r.next()&&r.getInt(1)==1&&r.getString(2).equals("cancel prefix"),"canceled prefix changed");
                    check(r.next()&&r.getInt(1)==11&&r.getString(2).equals("loss prefix")&&!r.next(),"canceled/lost file continued or replayed");
                }
                System.out.println("files121_independent_cancellation_process_loss_and_explicit_recovery_no_replay=passed");
                return;
            }
            if(args.length==1&&args[0].equals("ui")) {
                try(ResultSet r=s.executeQuery("SELECT ID,TXT,HEX_ENCODE(RAW) FROM UI_FILE121 ORDER BY ID")) {
                    check(r.next()&&r.getInt(1)==1&&r.getString(2).equals("original; 中文😀")&&r.getString(3).equalsIgnoreCase("00FF80"),"UI original exact bytes changed");
                    check(r.next()&&r.getInt(1)==2&&r.getString(2).equals("prefix")&&r.getString(3).equals("")&&!r.next(),"UI file or recovery replayed writes");
                }
                System.out.println("files121_independent_UI_original_bytes_partial_prefix_and_recovery_no_replay=passed");
                return;
            }
            try(ResultSet r=s.executeQuery("SELECT ID,TXT FROM FILE121 ORDER BY ID")) {
                check(r.next()&&r.getInt(1)==1&&r.getString(2).equals("original; 中文😀"),"original file text changed");
                check(r.next()&&r.getInt(1)==2&&r.getString(2).equals("prefix")&&!r.next(),"invalid or rejected file executed later writes");
            }
            try(ResultSet r=s.executeQuery("SELECT Y FROM FILE_PROC121(41)")) {check(r.next()&&r.getInt(1)==42&&!r.next(),"PSQL file delimiter changed procedure");}
        }
        System.out.println("files121_independent_original_text_PSQL_prefix_commit_and_unexecuted_suffixes=passed");
    }
}
