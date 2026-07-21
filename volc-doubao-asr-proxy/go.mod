module github.com/example/volc-doubao-asr-proxy

go 1.23

replace github.com/example/sauc-sdk-go => ../sauc_sdk_go

require (
	github.com/example/sauc-sdk-go v0.0.0-00010101000000-000000000000
	github.com/google/uuid v1.6.0
	github.com/gorilla/websocket v1.5.3
	github.com/segmentio/kafka-go v0.4.51
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/klauspost/compress v1.15.9 // indirect
	github.com/pierrec/lz4/v4 v4.1.15 // indirect
)
