import io.github.spannm.jackcess.*;
import java.io.File;

// Direct Jet/ACE creation and readback, independent of JDBC and its cache.
public class AccessFixture {
    public static void main(String[] args) throws Exception {
        File file = new File(args[1]);
        Database.FileFormat format = Database.FileFormat.valueOf(args[0]);
        if (args.length == 2) {
            if (file.exists()) throw new IllegalStateException("Refuse to overwrite an existing file");
            try (Database db = DatabaseBuilder.create(format, file)) {
                Table records = new TableBuilder("Records")
                    .addColumn(new ColumnBuilder("ID", DataType.LONG))
                    .addColumn(new ColumnBuilder("Label", DataType.TEXT))
                    .withPrimaryKey("ID").toTable(db);
                records.addRow(1, "原始值");
            }
        } else {
            try (Database db = DatabaseBuilder.open(file)) {
                if (db.getFileFormat() != format) throw new IllegalStateException("Unexpected file format");
                Table records = db.getTable("Records");
                if (records.getRowCount() != args.length - 2) {
                    throw new IllegalStateException("Unexpected stored row count");
                }
                for (Row row : records) {
                    int id = row.getInt("ID");
                    if (id < 1 || id > args.length - 2 || !args[id + 1].equals(row.get("Label"))) {
                        throw new IllegalStateException("Unexpected stored value");
                    }
                }
            }
        }
    }
}
