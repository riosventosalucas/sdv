package main

import "log"

type Account struct {
	Name  string
	Admin bool
}

func platformAdmin(name string) bool {
	return role(name, "") == 3
}

func (p *Page) loadAccounts() error {
	rows, err := db.Query("SELECT u.name, a.name IS NOT NULL FROM users u LEFT JOIN platform_admins a ON a.name=u.name ORDER BY a.name IS NULL,u.name")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var account Account
		if err := rows.Scan(&account.Name, &account.Admin); err != nil {
			return err
		}
		p.Accounts = append(p.Accounts, account)
	}
	return rows.Err()
}

func changeAdmin(actor, name, action string) string {
	if name == "admin" || actor == name || !slug.MatchString(name) {
		return "No podés cambiar el rol de tu propia cuenta ni el de admin."
	}
	const failed = "No se pudo cambiar el rol. Actualizá la página y revisá el usuario."
	tx, err := db.Begin()
	if err != nil {
		return failed
	}
	defer tx.Rollback()
	var current string
	if tx.QueryRow("SELECT name FROM platform_admins WHERE name=? FOR UPDATE", actor).Scan(&current) != nil {
		return "Necesitás ser administrador global."
	}
	switch action {
	case "promote":
		_, err = tx.Exec("INSERT INTO platform_admins(name) VALUES(?)", name)
	case "demote":
		_, err = tx.Exec("DELETE FROM platform_admins WHERE name=?", name)
		if err == nil {
			// Un token global anterior nunca debe reactivarse al recuperar el rol.
			_, err = tx.Exec("DELETE FROM mcp_tokens WHERE owner=? AND scope='*'", name)
		}
	default:
		return failed
	}
	if err != nil || tx.Commit() != nil {
		return failed
	}
	log.Printf("global role actor=%s user=%s action=%s", actor, name, action)
	return ""
}
