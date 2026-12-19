# Homebrew cask for the Hive Deck desktop app. This repository is its own tap:
#
#   brew tap kritnambutt/hive-deck https://github.com/kritnambutt/hive-deck
#   brew install --cask kritnambutt/hive-deck/hive-deck
#
# The release workflow sets version and sha256 after each desktop release (scripts/update-cask.sh).
cask "hive-deck" do
  arch arm: "arm64", intel: "amd64"

  version "0.0.10"
  sha256 arm:   "f13b2c75f8e34ba7eef72ba912e2f44aed85dcfb1ff4eaa3a182b072966d5c44",
         intel: "3627dcc74200e1d5c26630a6a0758573adacc8dcab24bf97534216b656b8a45b"

  url "https://github.com/kritnambutt/hive-deck/releases/download/v#{version}/hive-deck-desktop-darwin-#{arch}.zip"
  name "Hive Deck"
  desc "Desktop harness for commanding coding agents, with a live 3D office"
  homepage "https://github.com/kritnambutt/hive-deck"

  livecheck do
    url :url
    strategy :github_latest
  end

  # The app updates itself from GitHub releases.
  auto_updates true
  depends_on macos: ">= :big_sur"

  app "Hive Deck.app"

  # The app is ad-hoc signed, not notarized: without this macOS refuses to open it
  # ("Apple could not verify…"), because Homebrew marks what it downloads as quarantined.
  postflight do
    system_command "/usr/bin/xattr",
                   args:         ["-dr", "com.apple.quarantine", "#{appdir}/Hive Deck.app"],
                   must_succeed: false
  end

  zap trash: [
    "~/Library/Caches/agent-office/desktop",
    "~/Library/Caches/com.github.kritnambutt.hive-deck",
    "~/Library/Preferences/com.github.kritnambutt.hive-deck.plist",
    "~/Library/Saved Application State/com.github.kritnambutt.hive-deck.savedState",
  ]

  caveats <<~EOS
    If macOS still says it can't verify Hive Deck, run:
      xattr -dr com.apple.quarantine "#{appdir}/Hive Deck.app"
  EOS
end
