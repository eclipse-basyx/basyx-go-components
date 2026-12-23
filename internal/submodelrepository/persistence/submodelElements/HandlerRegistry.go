/*******************************************************************************
* Copyright (C) 2026 the Eclipse BaSyx Authors and Fraunhofer IESE
*
* Permission is hereby granted, free of charge, to any person obtaining
* a copy of this software and associated documentation files (the
* "Software"), to deal in the Software without restriction, including
* without limitation the rights to use, copy, modify, merge, publish,
* distribute, sublicense, and/or sell copies of the Software, and to
* permit persons to whom the Software is furnished to do so, subject to
* the following conditions:
*
* The above copyright notice and this permission notice shall be
* included in all copies or substantial portions of the Software.
*
* THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
* EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
* MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
* NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
* LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
* OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
* WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*
* SPDX-License-Identifier: MIT
******************************************************************************/

// Package submodelelements provides persistence handlers for various submodel element types.
package submodelelements

import (
	"database/sql"
	"fmt"

	"github.com/eclipse-aascw/aas-core3.2-golang/stringification"
	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
)

// handlerRegistry maps model type names to their factory functions.
// This centralizes handler creation and eliminates the large switch statement.
var handlerRegistry = map[types.ModelType]func(*sql.DB) PostgreSQLSMECrudInterface{
	types.ModelTypeAnnotatedRelationshipElement: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLAnnotatedRelationshipElementHandler(db)
	},
	types.ModelTypeBasicEventElement: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLBasicEventElementHandler(db)
	},
	types.ModelTypeBlob: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLBlobHandler(db)
	},
	types.ModelTypeCapability: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLCapabilityHandler(db)
	},
	types.ModelTypeEntity: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLEntityHandler(db)
	},
	types.ModelTypeFile: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLFileHandler(db)
	},
	types.ModelTypeMultiLanguageProperty: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLMultiLanguagePropertyHandler(db)
	},
	types.ModelTypeOperation: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLOperationHandler(db)
	},
	types.ModelTypeProperty: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLPropertyHandler(db)
	},
	types.ModelTypeRange: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLRangeHandler(db)
	},
	types.ModelTypeReferenceElement: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLReferenceElementHandler(db)
	},
	types.ModelTypeRelationshipElement: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLRelationshipElementHandler(db)
	},
	types.ModelTypeSubmodelElementCollection: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLSubmodelElementCollectionHandler(db)
	},
	types.ModelTypeSubmodelElementList: func(db *sql.DB) PostgreSQLSMECrudInterface {
		return NewPostgreSQLSubmodelElementListHandler(db)
	},
}

// GetSMEHandlerByModelType creates a handler for a supported element type.
func GetSMEHandlerByModelType(modelType types.ModelType, db *sql.DB) (PostgreSQLSMECrudInterface, error) {
	factory, exists := handlerRegistry[modelType]
	if !exists {
		stringModelType, ok := stringification.ModelTypeToString(modelType)
		if !ok {
			stringModelType = "unknown"
		}
		return nil, common.NewErrBadRequest(fmt.Sprintf("unknown model type: %s", stringModelType))
	}

	return factory(db), nil
}
