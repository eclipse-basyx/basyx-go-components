# Notices for Eclipse BaSyx

This content is produced and maintained by the Eclipse BaSyx project.

* Project home: https://projects.eclipse.org/projects/dt.basyx

## Trademarks

Eclipse BaSyx is a trademark of the Eclipse Foundation.

The example and test AAS packages contain the logos of the
Fraunhofer-Gesellschaft and the Industrial Digital Twin Association (IDTA).
They are trademarks of their owners.

## Copyright

All content is the property of the respective authors or their employers.
For more information regarding authorship of content, please consult the
listed source code repository logs.

## Declared Project Licenses

This program and the accompanying materials are made available under the
terms of the MIT License which is available at
https://opensource.org/licenses/MIT.

SPDX-License-Identifier: MIT

See [REUSE.toml](REUSE.toml) for the license of each file.

## Source Code

The project maintains the following source code repositories:

* https://github.com/eclipse-basyx/basyx-go-components

## Third-party Content

### Content in this repository

The OpenAPI specifications in `cmd/*/openapi.yaml` and
`internal/common/swagger_part*_schemas` are adapted from the IDTA
"Specification of the Asset Administration Shell" Part 1 and Part 2
(CC-BY-4.0), Copyright Industrial Digital Twin Association e.V. (IDTA). BaSyx
adapted and extended them. The BaSyx Company Lookup and Digital
Product Passport specifications are BaSyx's own and MIT licensed.

* https://github.com/admin-shell-io/aas-specs-api

The IDTA Submodel Templates in
`internal/submodelrepository/integration_tests/bodies/post/smt` (CC-BY-4.0),
Copyright Industrial Digital Twin Association e.V. (IDTA), are used as test
data.

* https://github.com/admin-shell-io/submodel-templates

`internal/aasenvironment/integration_tests/testdata/combined_example/IFCShell.aasx`
contains the "Infra-Bridge" IFC sample of the buildingSMART Certification
datasets (CC-BY-4.0), (C) buildingSMART International Ltd.

* https://github.com/buildingSMART/Certification-datasets

`internal/aasenvironment/integration_tests/testdata/HARTING_AAS_09140009950.aasx`
is a product AAS of the HARTING Technology Group, used as test data with
permission. It is not licensed under the MIT License, see
[LICENSES/LicenseRef-UsedWithPermission.txt](LICENSES/LicenseRef-UsedWithPermission.txt).

### Go modules built into the services

aas-core3.2-golang (MIT), part of Eclipse AAS Core Works:

* https://github.com/eclipse-aascw/aas-core3.2-golang

aas-package3-golang (MIT), part of AAS Core Works:

* https://github.com/aas-core-works/aas-package3-golang

Eclipse Paho MQTT Go client (EPL-2.0 OR BSD-3-Clause), part of Eclipse Paho:

* https://github.com/eclipse-paho/paho.golang

go-amqp (MIT), the AMQP 1.0 client for eventing:

* https://github.com/Azure/go-amqp

franz-go (BSD-3-Clause), the Kafka client for eventing:

* https://github.com/twmb/franz-go

AWS SDK for Go v2 (Apache-2.0), for S3 file storage. Its NOTICE file says:
"AWS SDK for Go. Copyright 2015 Amazon.com, Inc. or its affiliates. All
Rights Reserved. Copyright 2014-2015 Stripe, Inc."

* https://github.com/aws/aws-sdk-go-v2

go-oidc (Apache-2.0) and go-jose (Apache-2.0), which verify OIDC access
tokens. go-oidc's NOTICE file says: "CoreOS Project. Copyright 2014 CoreOS,
Inc. This product includes software developed at CoreOS, Inc.
(http://www.coreos.com/)."

* https://github.com/coreos/go-oidc
* https://github.com/go-jose/go-jose

goqu (MIT), the SQL query builder, and pgx (MIT), the PostgreSQL driver:

* https://github.com/doug-martin/goqu
* https://github.com/jackc/pgx

chi (MIT) and chi cors (MIT), the HTTP router and CORS middleware:

* https://github.com/go-chi/chi
* https://github.com/go-chi/cors

Google's uuid (BSD-3-Clause):

* https://github.com/google/uuid

json-iterator (MIT):

* https://github.com/json-iterator/go

Model Context Protocol Go SDK (Apache-2.0 AND MIT), for the MCP endpoint.
The project is moving from MIT to Apache-2.0; contributions whose authors
have not agreed to relicense stay MIT:

* https://github.com/modelcontextprotocol/go-sdk

Viper (MIT), which reads the configuration:

* https://github.com/spf13/viper

OpenTelemetry Go and its autoexport exporter (Apache-2.0 AND BSD-3-Clause;
parts are taken from the Go standard library):

* https://github.com/open-telemetry/opentelemetry-go
* https://github.com/open-telemetry/opentelemetry-go-contrib

go.yaml.in/yaml/v3 (MIT AND Apache-2.0). Its NOTICE file says: "Copyright
2011-2016 Canonical Ltd."

* https://github.com/yaml/go-yaml

golang.org/x/net and golang.org/x/sync (BSD-3-Clause):

* https://cs.opensource.google/go/x/net
* https://cs.opensource.google/go/x/sync

The indirect dependencies are listed in [go.mod](go.mod). The service images
contain the license and notice files of Go and of every module built into
them under `/licenses/third-party`. These indirect dependencies built into
the services ship a NOTICE file:

* smithy-go (Apache-2.0), used by the AWS SDK:
  "Copyright Amazon.com, Inc. or its affiliates. All Rights Reserved."
  https://github.com/aws/smithy-go
* Prometheus client_golang, client_model, common and procfs (procfs only on
  Linux) (Apache-2.0), used by the OpenTelemetry autoexport: "Copyright
  2012-2015 The Prometheus Authors" (common: 2015, procfs: 2014-2015). "This product
  includes software developed at SoundCloud Ltd. (http://soundcloud.com/)."
  client_golang also includes perks (Copyright
  2013-2015 Blake Mizerany, Björn Rabenstein) and Go support for Protocol
  Buffers (Copyright 2010 The Go Authors).
  https://github.com/prometheus/client_golang,
  https://github.com/prometheus/client_model,
  https://github.com/prometheus/common,
  https://github.com/prometheus/procfs
* gRPC-Go (Apache-2.0), used by the OpenTelemetry OTLP exporters:
  "Copyright 2014 gRPC authors." https://github.com/grpc/grpc-go

### Go modules used only for tests and linting

These are not part of the service binaries.

* testify (MIT): https://github.com/stretchr/testify
* go-sqlmock (BSD-3-Clause): https://github.com/DATA-DOG/go-sqlmock
* go-ruleguard DSL (BSD-3-Clause): https://github.com/quasilyte/go-ruleguard
* jsonschema (Apache-2.0): https://github.com/santhosh-tekuri/jsonschema
* gopkg.in/yaml.v3 (MIT AND Apache-2.0, "Copyright 2011-2016 Canonical
  Ltd."): https://github.com/go-yaml/yaml

## Cryptography

Content may contain encryption software. The country in which you are
currently may have restrictions on the import, possession, and use, and/or
re-export to another country, of encryption software. BEFORE using any
encryption software, please check the country's laws, regulations and
policies concerning the import, possession, or use, and re-export of
encryption software, to see if this is permitted.
