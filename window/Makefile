PREFIX ?= /usr
BIN = $(DESTDIR)$(PREFIX)/bin
QT_BIN ?= $(shell pkg-config --variable=bindir Qt6Core)
QT_TOOLS ?= $(shell pkg-config --variable=libexecdir Qt6Core)

.PHONY: build generate test install

build: generate
	CGO_ENABLED=1 go build -buildmode=pie -trimpath -ldflags '-s -w' -o build/hikari-ui .

generate: bridge_generated.moc resources_generated.cpp

bridge_generated.moc: qt.cpp
	$(QT_TOOLS)/moc $< -o $@

# Keep resources in the executable. A changed QML file also invalidates the
# Go build cache because the generated C++ source is part of this package.
resources_generated.cpp: $(shell find ui -type f) ../packaging/hikari.png
	cd ui && $(QT_TOOLS)/rcc -project | sed '/<qresource>/a <file alias="appicon.png">../../packaging/hikari.png</file>' | $(QT_TOOLS)/rcc -name hikari -o ../$@ -

test: generate
	go test ./...
	QML_XHR_ALLOW_FILE_READ=1 QT_QPA_PLATFORM=offscreen QT_QUICK_BACKEND=software $(QT_BIN)/qmltestrunner -import ui/vendor/qml -input tests
	QML_XHR_ALLOW_FILE_READ=1 QT_QPA_PLATFORM=offscreen QT_QUICK_BACKEND=software LITHIC_DESIGN=material $(QT_BIN)/qmltestrunner -import ui/vendor/qml -input tests

install:
	install -Dm755 build/hikari-ui $(BIN)/hikari-ui