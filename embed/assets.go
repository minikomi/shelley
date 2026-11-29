package embed

import _ "embed"

//go:embed edit-with-shelley.html
var Snippet string

//go:embed install.txt
var Install string

//go:embed draft.py
var Draft string

//go:embed site-widget.js
var Widget string

//go:embed composer.html
var Composer string

//go:embed live.html
var Live string
