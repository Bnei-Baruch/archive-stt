package cmd

import (
	"github.com/spf13/viper"

	"github.com/Bnei-Baruch/archive-stt/kmedia"
	"github.com/Bnei-Baruch/archive-stt/mdb"
)

// openMDB is MDB at mdb.url (read only); nil if it is empty. Nothing is asked until the first query
func openMDB() *mdb.Client {
	u := viper.GetString("mdb.url")
	if u == "" {
		return nil
	}
	m, err := mdb.Open(u)
	if err != nil {
		fatal("mdb: %v", err)
	}
	return m
}

// newKmedia is the kmedia client on the configured services: units and files from m (nil -- kmedia.ErrNoUnits
// when one is asked for), doc2html from kmedia.url, files from kmedia.cdn-url
func newKmedia(m *mdb.Client) *kmedia.Client {
	var units kmedia.Units
	if m != nil {
		units = &kmedia.MDB{DB: m.DB}
	}
	return kmedia.New(viper.GetString("kmedia.url"), viper.GetString("kmedia.cdn-url"),
		viper.GetDuration("kmedia.timeout"), units)
}
