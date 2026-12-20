package settings

type DataBase struct {
	Host        string `json:"host"`
	Port        uint   `json:"port"`
	User        string `json:"user"`
	Password    string `json:"-" protected:"true"`
	Name        string `json:"name"`
	TablePrefix string `json:"table_prefix"`
	// SSLMode is how the driver secures the connection, in the words of the
	// database: disable, require, verify-ca, verify-full or prefer for postgres,
	// and false, true, skip-verify or preferred for mysql. Empty leaves it to
	// the driver, which does not encrypt then.
	SSLMode string `json:"ssl_mode"`
}

var DataBaseSettings = &DataBase{}

func (d *DataBase) GetName() string {
	return d.Name
}

func (d *DataBase) GetHost() string {
	return d.Host
}

func (d *DataBase) GetPassword() string {
	return d.Password
}

func (d *DataBase) GetPort() uint {
	return d.Port
}

func (d *DataBase) GetUser() string {
	return d.User
}

// GetSSLMode is optional for the drivers: older ones do not ask for it.
func (d *DataBase) GetSSLMode() string {
	return d.SSLMode
}
