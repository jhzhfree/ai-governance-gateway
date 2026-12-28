import org.flywaydb.core.Flyway;
import java.sql.DriverManager;

// Only called with the ephemeral, loopback PostgreSQL port allocated by the drill.
class IamRecovery {
    public static void main(String[] args) throws Exception {
        String url = "jdbc:postgresql://127.0.0.1:" + Integer.parseInt(args[0]) + "/";
        boolean upgrade = args[1].equals("upgrade");
        int expected = switch (args[1]) {
            case "seed", "previous" -> 27;
            case "upgrade", "restored" -> 28;
            default -> throw new IllegalArgumentException("Unknown drill step");
        };
        if (args[1].equals("seed")) {
            var before = connect(url + "iam", 27);
            before.migrate();
            before.validate();
            try (var db = DriverManager.getConnection(url + "iam", "postgres", "");
                 var stmt = db.createStatement()) {
                stmt.executeUpdate("INSERT INTO audit_event(event_type,actor,target) VALUES('RESTORE_CHECK','lab','v27')");
            }
        }
        String database = url + (switch (args[1]) {
            case "previous" -> "iam_previous";
            case "restored" -> "iam_restored";
            default -> "iam";
        });
        var flyway = connect(database, expected);
        if (upgrade) flyway.migrate();
        verify(database, flyway, expected);
    }

    static Flyway connect(String url, int version) {
        return Flyway.configure().dataSource(url, "postgres", "")
            .locations("classpath:db/migration").target(String.valueOf(version)).load();
    }

    static void verify(String url, Flyway flyway, int expected) throws Exception {
        flyway.validate();
        if (!flyway.info().current().getVersion().toString().equals(String.valueOf(expected)))
            throw new IllegalStateException("Unexpected IAM migration version");
        try (var db = DriverManager.getConnection(url, "postgres", "");
             var stmt = db.createStatement();
             var rows = stmt.executeQuery("SELECT count(*) FROM audit_event WHERE event_type='RESTORE_CHECK' AND actor='lab' AND target='v27'")) {
            if (!rows.next() || rows.getLong(1) != 1) throw new IllegalStateException("Missing restored audit record");
        }
    }
}
