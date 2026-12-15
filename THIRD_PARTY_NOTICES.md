# Third-Party Notices

Link Core contains software derived from
[`danielpaulus/go-ios`](https://github.com/danielpaulus/go-ios), pinned by
iOS OTA to an exact upstream commit and modified by the
repository-owned downstream patch.

The Universal HID request format and touchscreen report encoding are adapted
from [OpenDevice](https://github.com/oops-workplace/opendevice/blob/d49b95b839c133e2e7e588147b2caab63fec69e4/opendevice/input/hid.py).
OpenDevice is MIT licensed under the same terms below.

The accessibility wire format and trait mapping are informed by the
[iphone-cli accessibility implementation](https://github.com/HyunSeob/iphone-cli/tree/a614a2c7d4a56486157457bfe466f3c6a76b7a64/src/ax).
The Go implementation uses the already pinned property list and DTX packages.
Session-scoped media teardown follows the CoreDevice field mapping in
[iphone-cli media control](https://github.com/HyunSeob/iphone-cli/blob/a614a2c7d4a56486157457bfe466f3c6a76b7a64/src/device/media.rs).
The display and system-output protocol is also documented by
[pymobiledevice3](https://github.com/doronz88/pymobiledevice3/blob/0af81160865d83183f396486148347a02a9b7983/docs/guides/screen-mirroring.md).
iOS OTA uses its own Go and AudioToolbox implementation.

The keyboard report format follows the MIT-licensed
[idevice 0.1.68](https://docs.rs/idevice/0.1.68/src/idevice/services/core_device/hid.rs.html)
implementation by Jackson Coxson.

The direct accessibility snapshot request uses the protocol mapping
documented by [ipb](https://github.com/ipbtools/ipb/tree/8c227a10710dad479852aa0203de729fed57471b).

## MIT License

Copyright (c) 2026 Borealin and ipbtools contributors

Copyright 2026 Jackson Coxson

Copyright (c) 2026 HyunSeob

Copyright (c) 2026 cyrilchan

Copyright (c) 2019 danielpaulus

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
