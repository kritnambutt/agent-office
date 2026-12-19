# Homebrew cask for the Hive Deck desktop app. This repository is its own tap:
#
#   brew tap kritnambutt/hive-deck https://github.com/kritnambutt/hive-deck
#   brew install --cask kritnambutt/hive-deck/hive-deck
#
# The release workflow sets version and sha256 after each desktop release (scripts/update-cask.sh).
cask "hive-deck" do
  arch arm: "arm64", intel: "amd64"

  version "0.0.13"
  sha256 arm:   "b1dd1f49a2db78aa47782e85a093a242b278f5515c50cc88b79f0c94867bf78e",
         intel: "0dd5ed303af779d55e54cc1b08528aa575daa2aae910dfb1d13715a5b4df73ee"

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
