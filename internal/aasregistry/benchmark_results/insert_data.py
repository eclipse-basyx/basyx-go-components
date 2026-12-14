# Copyright (C) 2026 the Eclipse BaSyx Authors and Fraunhofer IESE
#
# Permission is hereby granted, free of charge, to any person obtaining
# a copy of this software and associated documentation files (the
# "Software"), to deal in the Software without restriction, including
# without limitation the rights to use, copy, modify, merge, publish,
# distribute, sublicense, and/or sell copies of the Software, and to
# permit persons to whom the Software is furnished to do so, subject to
# the following conditions:
#
# The above copyright notice and this permission notice shall be
# included in all copies or substantial portions of the Software.
#
# THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
# EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
# MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
# NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
# LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
# OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
# WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
#
# SPDX-License-Identifier: MIT

import requests
import uuid
import copy
import json

# --- Config ---
URL = "http://localhost:5004/shell-descriptors"
JSON_FILE = "bodies/testbench.json"  # path to your file
INSERT_COUNT = 30000  # Change number if you want more inserts
INSERT_LIST_ONCE = True  # If JSON file is a list, insert each element once

# --- Load JSON file ---
with open(JSON_FILE, "r", encoding="utf-8") as f:
    payload_template = json.load(f)

# Allow the JSON file to contain a single object or a list of objects.
if isinstance(payload_template, list):
    payload_templates = payload_template
else:
    payload_templates = [payload_template]


# --- POST loop ---
if INSERT_LIST_ONCE and len(payload_templates) > 1:
    total_inserts = len(payload_templates)
else:
    total_inserts = INSERT_COUNT

for i in range(total_inserts):
    template = payload_templates[i % len(payload_templates)]
    payload = copy.deepcopy(template)

    # Unique Descriptor ID
    payload["id"] = f"https://example.org/aas/{uuid.uuid4()}"

    # Unique Submodel IDs
    for sm in payload.get("submodelDescriptors", []):
        sm["id"] = f"https://example.org/submodel/{uuid.uuid4()}"
        sm.pop("createdAt", None)

    # Remove createdAt fields before POST
    payload.pop("createdAt", None)


    # Post it
    resp = requests.post(URL, json=payload)

    print(f"POST {i}: HTTP {resp.status_code}")
