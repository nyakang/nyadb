import java.sql.*;
import java.util.*;

/** Independent original JDBC validation of public builtin provider effects. */
public final class FirebirdPublicReadback122 {
 public static void main(String[] args)throws Exception {
  Properties p=new Properties();p.setProperty("user","SYSDBA");p.setProperty("password",System.getenv("NYADB_FIREBIRD_PASSWORD"));
  if(args.length==1&&args[0].equals("shell")) {
   try(Connection c=DriverManager.getConnection(System.getenv("NYADB_FIREBIRD_JDBC_URL"),p);Statement s=c.createStatement();ResultSet r=s.executeQuery("SELECT ID,TXT,HEX_ENCODE(RAW),N FROM PUB_SHELL122")) {
    if(!r.next()||r.getLong(1)!=9007199254740993L||!r.getString(2).equals("public edited 中文😀")||!r.getString(3).equalsIgnoreCase("00FF80")||r.getObject(4)!=null||r.next())throw new IllegalStateException("public shell edited bytes changed or SQL replayed");
   }
   System.out.println("public122_independent_original_shell_edit_bytes_and_recovery_no_replay=passed");return;
  }
  try(Connection c=DriverManager.getConnection(System.getenv("NYADB_FIREBIRD_JDBC_URL"),p);Statement s=c.createStatement();ResultSet r=s.executeQuery("SELECT ID,TXT,HEX_ENCODE(RAW) FROM PUB_BOOT122")) {
   if(!r.next()||r.getInt(1)!=1||!r.getString(2).equals("public 中文😀")||!r.getString(3).equalsIgnoreCase("00FF80")||r.next())throw new IllegalStateException("public bootstrap original bytes changed");
  }
  System.out.println("public122_independent_original_provider_bootstrap_bytes=passed");
 }
}
