#!/usr/bin/env bash

cd /go
apt-get install libegl1-mesa-dev libgles2-mesa-dev libx11-dev xorg-dev -y
go get -u fyne.io/fyne/v2/cmd/fyne fyne.io/fyne/v2
#mkdir -p /go/src/fyne.io
#cd src/fyne.io
#git clone https://github.com/fyne-io/fyne.git
#cd fyne
#git checkout v1.2.0
#go install -v ./cmd/fyne
#fyne package -os android fyne.io/fyne/cmd/hello
echo "fyne install success"
mkdir -p /go/src/github.com/Ele-W/oryumo
cp -R /app/* /go/src/github.com/Ele-W/oryumo
cd /go/src/github.com/Ele-W/oryumo
#go get -u fyne.io/fyne fyne.io/fyne/cmd/fyne
rm cmd/oryumo-client/sdk.go
#go get -u ./...
#go mod tidy
#rm -rf /go/src/golang.org/x/mobile
echo "tidy success"
cd /go/src/github.com/Ele-W/oryumo
go mod vendor
cd vendor
cp -R * /go/src
cd ..
rm -rf vendor
#rm -rf ~/.cache/*
echo "vendor success"
cd gui/oryumo-client
fyne package -appID org.oryumo.client -os android -icon ../../docs/logo.png
mv oryumo-client.apk /app/android_client.apk
echo "android build success"
