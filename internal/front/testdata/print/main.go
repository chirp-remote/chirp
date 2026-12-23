// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 Fabrintek Engenharia Digital Ltda

// Command print shows the address a build of package front resolves to.
package main

import (
	"fmt"

	"github.com/barahn/chirp/internal/front"
)

func main() { fmt.Println(front.URL()) }
