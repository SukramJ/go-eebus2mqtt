module github.com/SukramJ/go-eebus2mqtt

go 1.27.5

require (
	github.com/SukramJ/go-bridgeui v0.7.0
	github.com/enbility/eebus-go v0.8.0
	github.com/enbility/ship-go v0.7.0
	github.com/enbility/spine-go v0.8.0
	github.com/skip2/go-qrcode v0.0.0-20200617195104-da1b6568686e
	golang.org/x/sync v0.25.0
	gopkg.in/yaml.v3 v3.0.1
	sukramj.dev/go-ha-catalog v0.6.1
	sukramj.dev/go-hamqtt v0.45.0
	sukramj.dev/go-mqtt v1.9.1
)

require (
	github.com/enbility/go-avahi v1.1.0 // indirect
	github.com/enbility/zeroconf/v3 v3.0.0 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	github.com/golanguzb70/lrucache v1.2.0 // indirect
	github.com/gorilla/websocket v1.5.3 // indirect
	github.com/govalues/decimal v0.1.36 // indirect
	github.com/miekg/dns v1.1.73 // indirect
	github.com/rickb777/period v1.0.22 // indirect
	github.com/rickb777/plural v1.4.7 // indirect
	gitlab.com/c0b/go-ordered-json v0.0.0-20201030195603-febf46534d5a // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

replace github.com/enbility/spine-go => github.com/SukramJ/spine-go v0.8.0-sukramj.1

replace github.com/enbility/ship-go => github.com/SukramJ/ship-go v0.7.0-sukramj.1

replace github.com/enbility/eebus-go => github.com/SukramJ/eebus-go v0.8.0-sukramj.2
