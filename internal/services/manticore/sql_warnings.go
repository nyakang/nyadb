package manticore

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strconv"
	"strings"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/nyakang/nyadb/internal/db/contract"
)

func (l *queryLease) captureWarnings(ctx context.Context, original *nativeSQLStatement) (string, error) {
	count, err := l.conn.(*warningConnection).originalWarnings()
	if err != nil {
		original.WarningError = err.Error()
		return original.WarningError, err
	}
	original.WarningCount = &count
	if count == 0 {
		return "", nil
	}
	observation := &contract.NativeMetadataObservation{Command: "SHOW WARNINGS"}
	original.Warnings = observation
	observation.Result, err = read(ctx, l.conn, observation.Command, 0, nil, nil)
	if err == nil && (!metadataShape(observation.Result, "Level", "Code", "Message") || len(observation.Result.Truncation) != 0 || len(observation.Result.Rows) != int(count)) {
		err = errors.New("original native warning details are incomplete")
	}
	var messages []string
	secret := l.s.profileSecret()
	for i, row := range observation.Result.Rows {
		for j := range row {
			if secret != "" {
				observation.Result.Rows[i][j].Text = strings.ReplaceAll(row[j].Text, secret, "[redacted]")
			}
		}
		if len(row) != 3 {
			continue
		}
		code, e := strconv.ParseUint(row[1].Text, 10, 16)
		if e != nil && err == nil {
			err = errors.New("original native warning code is invalid")
		}
		messages = append(messages, fmt.Sprintf("%s [%d]: %s", row[0].Text, code, row[2].Text))
	}
	if err != nil {
		var server *mysqldriver.MySQLError
		if errors.As(err, &server) {
			observation.ErrorCode, observation.SQLState = server.Number, string(server.SQLState[:])
		}
		observation.Error = safeError(err, secret).Error()
		original.WarningError = observation.Error
		messages = append(messages, "Original native warning details unavailable: "+observation.Error)
		if ctx.Err() != nil || !l.conn.(driver.Validator).IsValid() {
			l.mu.Lock()
			l.lost = true
			l.mu.Unlock()
			closeConnection(l.conn)
			err = errors.Join(contract.ErrSQLSessionLost, safeError(err, secret))
		} else {
			err = safeError(err, secret)
		}
	}
	return strings.Join(messages, "\n"), err
}
