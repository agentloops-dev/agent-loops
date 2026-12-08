#!/bin/zsh
# Build Dragon Rider for a GitHub release (#669, #4225): the window and this Mac's host in one app,
# signed with Developer ID, notarized and stapled, in a .dmg and a .zip, beside the Linux agentsd
# and dragon (#6448) as tarballs and a SHA256SUMS. The zip is for Macs that may not mount a disk
# image (#675: CyberArk, no hdiutil): unzip, then move the app to ~/Applications, which needs no
# admin rights.
#
# The DMG contains Dragon Rider.app. Each updater ZIP contains the same signed
# bundle with the name its updater expects (#7868, #5297, #4225).
#
#   scripts/release-host.sh 0.2.0 [build]        everything, into build/release/
#   scripts/release-host.sh --dry-run 0.2.0      ad-hoc signed, not notarized: proves the
#                                                build and the packaging with no certificate
#
# A release needs, on this Mac or the runner:
#   - the "Developer ID Application" identity in a keychain;
#   - ASC_KEY_ID, ASC_ISSUER_ID and ASC_KEY_PATH (the App Store Connect key's .p8), for
#     notarytool.
# A release's build also needs the release's public keys in Go/internal/releasesig/keys.go; it
# refuses the test keys. SHA256SUMS is signed after it, by cmd/release-sign (release.yml's
# publish job).
# The Linux agentsd (Go, #1136) has to be in App/Resources/servers already
# (scripts/build-linux-agentsd.sh, or the release workflow's linux job): Agent Loops carries
# it for servers, and the release offers it on its own for Linux hosts.
set -euo pipefail

root=${0:A:h:h}
dry=0
[[ ${1:-} == --dry-run ]] && { dry=1; shift }
version=${1:?usage: release-host.sh [--dry-run] VERSION [BUILD]}
build=${2:-1}
out=$root/build/release
servers=$root/App/Resources/servers
cd $root

for arch in x86_64 aarch64; do
    [[ -f $servers/agentsd-linux-$arch && -f $servers/agents-control-linux-$arch && -f $servers/github-mcp-linux-$arch && -f $servers/linear-mcp-linux-$arch && -f $servers/gitlab-mcp-linux-$arch && -f $servers/email-mcp-linux-$arch && -f $servers/jira-mcp-linux-$arch && -f $servers/slack-mcp-linux-$arch && -f $servers/googlechat-mcp-linux-$arch && -f $servers/whatsapp-mcp-linux-$arch && -f $servers/sentry-mcp-linux-$arch && -f $servers/betterstack-mcp-linux-$arch && -f $servers/forgejo-mcp-linux-$arch && -f $servers/bitbucket-mcp-linux-$arch && -f $servers/azuredevops-mcp-linux-$arch && -f $servers/azureboards-mcp-linux-$arch ]] || {
        print -u2 "No $servers/agentsd-linux-$arch, agents-control-linux-$arch, github-mcp-linux-$arch, linear-mcp-linux-$arch, gitlab-mcp-linux-$arch, email-mcp-linux-$arch, jira-mcp-linux-$arch, slack-mcp-linux-$arch, googlechat-mcp-linux-$arch, whatsapp-mcp-linux-$arch, sentry-mcp-linux-$arch, betterstack-mcp-linux-$arch, forgejo-mcp-linux-$arch, bitbucket-mcp-linux-$arch, azuredevops-mcp-linux-$arch or azureboards-mcp-linux-$arch: run scripts/build-linux-agentsd.sh first (with Docker or Go)."
        exit 1
    }
done

(( dry )) || Go/scripts/go.sh run ./cmd/release-sign check

rm -rf $out
mkdir -p $out
xcodegen generate --quiet

xcodebuild=(xcodebuild)
[[ -x $root/scripts/build-cache.sh ]] && xcodebuild=($root/scripts/build-cache.sh xcodebuild)
signing=()
# A dry run signs ad hoc: no identity, no profile, so nothing restricted can be signed in.
(( dry )) && signing=(CODE_SIGN_STYLE=Manual CODE_SIGN_IDENTITY=- PROVISIONING_PROFILE_SPECIFIER=
    CODE_SIGN_ENTITLEMENTS= OTHER_CODE_SIGN_FLAGS=)

print "archiving Dragon Rider $version ($build)…"
$xcodebuild archive -project Agents.xcodeproj -scheme AgentsHost -configuration Release \
    -destination 'generic/platform=macOS' -archivePath $out/AgentsHost.xcarchive \
    -skipPackagePluginValidation -skipMacroValidation \
    MARKETING_VERSION=$version AGENTS_MARKETING_VERSION=$version CURRENT_PROJECT_VERSION=$build \
    $signing > $out/archive.log 2>&1 || {
    grep -E "error:|BUILD FAILED|ARCHIVE FAILED" $out/archive.log | head -20 >&2
    print -u2 "archive failed; the log is $out/archive.log"
    exit 1
}

app="$out/export/Dragon Rider.app"
if (( dry )); then
    mkdir -p $out/export
    ditto "$out/AgentsHost.xcarchive/Products/Applications/Dragon Rider.app" "$app"
else
    cat > $out/export.plist <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>method</key><string>developer-id</string>
  <key>teamID</key><string>6T4RVD5724</string>
  <key>signingStyle</key><string>manual</string>
  <key>signingCertificate</key><string>Developer ID Application</string>
</dict></plist>
EOF
    xcodebuild -exportArchive -archivePath $out/AgentsHost.xcarchive -exportPath $out/export \
        -exportOptionsPlist $out/export.plist > $out/export.log 2>&1 || {
        tail -20 $out/export.log >&2
        exit 1
    }
fi

# What the bundle must hold, signed: the helpers, the MCP servers it ships (#700) and the
# Linux agentsd.
for helper in agentsd agents-control github-mcp linear-mcp gitlab-mcp email-mcp jira-mcp slack-mcp googlechat-mcp whatsapp-mcp sentry-mcp betterstack-mcp forgejo-mcp bitbucket-mcp azuredevops-mcp azureboards-mcp workspace-commands dragon loops; do
    [[ -e "$app/Contents/Helpers/$helper" ]] || { print -u2 "Dragon Rider has no Helpers/$helper"; exit 1 }
done
[[ $("$app/Contents/Helpers/agentsd" --version) == "$version (go)" ]] ||
    { print -u2 "agentsd does not report release version $version"; exit 1 }
[[ $("$app/Contents/Helpers/agents-control" --version) == "agents-control $version (go)" ]] ||
    { print -u2 "agents-control does not report release version $version"; exit 1 }
codesign --verify --deep --strict "$app"
print "signed: $(codesign -dvv "$app" 2>&1 | sed -n 's/^Authority=//p' | head -1)"

dmg=$out/Dragon-Rider-$version.dmg
stage=$out/dmg
mkdir -p $stage
ditto "$app" "$stage/Dragon Rider.app"
ln -s /Applications $stage/Applications
hdiutil create -quiet -volname "Dragon Rider" -srcfolder $stage -fs HFS+ -format UDZO $dmg
rm -rf $stage

if (( ! dry )); then
    codesign --sign "Developer ID Application" --timestamp $dmg
    : ${ASC_KEY_ID:?} ${ASC_ISSUER_ID:?} ${ASC_KEY_PATH:?}
    print "notarizing $dmg…"
    xcrun notarytool submit $dmg --key $ASC_KEY_PATH --key-id $ASC_KEY_ID \
        --issuer $ASC_ISSUER_ID --wait --timeout 30m
    xcrun stapler staple $dmg
    xcrun stapler validate $dmg
    spctl --assess --type open --context context:primary-signature --verbose $dmg
    # Notarizing the image notarized the app inside it: staple its ticket for the zip too.
    xcrun stapler staple "$app"
fi
# Verify the copy from each archive. Copying or renaming it must preserve the
# signature and ticket. The dry run checks the same paths with an ad hoc signature.
bridge=$out/bridge
for old zip in "Agent Loops" Agent-Loops Agents Agents "Agents Host" Agents-Host; do
    mkdir -p "$bridge/source" "$bridge/unpacked"
    ditto "$app" "$bridge/source/$old.app"
    ditto -c -k --keepParent "$bridge/source/$old.app" "$out/$zip-$version.zip"
    ditto -x -k "$out/$zip-$version.zip" "$bridge/unpacked"
    packed="$bridge/unpacked/$old.app"
    [[ -x "$packed/Contents/MacOS/Agents Host" ]]
    codesign --verify --deep --strict "$packed"
    if (( ! dry )); then
        xcrun stapler validate "$packed"
        spctl --assess --type execute --verbose "$packed"
    fi
    rm -rf "$bridge"
done

for arch in x86_64 aarch64; do
    # The MCP servers and the web page go beside it: a Linux host puts the servers in its bin/,
    # and one with the control role serves the page (#7288), which the archive above built.
    $root/scripts/release-linux-tarball.sh $servers $root/Web/dist $arch $out/agentsd-linux-$arch-$version.tar.gz
done
# dragon, the command-line client (#6448), on its own for macOS and Linux: a person who has no
# Dragon Rider.app, or a Linux machine, downloads it from here.
dragon_flags=()
(( dry )) && dragon_flags=(--dry-run)
$root/scripts/build-dragon.sh $dragon_flags $version $out
(cd $out && shasum -a 256 *.dmg *.zip *.tar.gz > SHA256SUMS)
print "\n$out:"
(cd $out && ls -lh *.dmg *.zip *.tar.gz SHA256SUMS)
