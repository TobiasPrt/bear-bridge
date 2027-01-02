# Writes DS_Store, which tells Finder how the window of the disk image looks:
#
#   python3 -m venv /tmp/layout
#   /tmp/layout/bin/pip install ds_store==1.3.4 mac_alias==2.2.4
#   /tmp/layout/bin/python app/disk-image/layout.py
#
# Everything in it is made up here, so that nothing about your Mac gets into it.
# The text and the arrow are in background.swift.
import datetime
import pathlib

from ds_store import DSStore
from mac_alias import ALIAS_FIXED_DISK, ALIAS_KIND_FILE, Alias, TargetInfo, VolumeInfo

# Finder finds the picture by the names. The dates and numbers only have to be there.
date = datetime.datetime(2027, 1, 1, tzinfo=datetime.timezone.utc)
picture = Alias(
    volume=VolumeInfo("Bear Bridge", date, b"H+", ALIAS_FIXED_DISK, 0, b"\0\0", posix_path="/Volumes/Bear Bridge"),
    target=TargetInfo(
        ALIAS_KIND_FILE, "background.tiff", 0, 0, date, b"\0\0\0\0", b"\0\0\0\0", folder_name=".background",
        carbon_path="Bear Bridge:.background:\0background.tiff", posix_path="/.background/background.tiff",
    ),
)

file = pathlib.Path(__file__).with_name("DS_Store")
file.unlink(missing_ok=True)
with DSStore.open(str(file), "w+") as store:
    store["."]["vSrn"] = ("long", 1)
    store["."]["icvl"] = ("type", b"icnv")
    store["."]["bwsp"] = {
        "WindowBounds": "{{390, 240}, {660, 420}}",
        "ShowToolbar": False,
        "ShowSidebar": False,
        "ContainerShowSidebar": False,
        "PreviewPaneVisibility": False,
        "ShowPathbar": False,
        "ShowStatusBar": False,
        "ShowTabView": False,
        "SidebarWidth": 0,
    }
    store["."]["icvp"] = {
        "viewOptionsVersion": 1,
        "backgroundType": 2,
        "backgroundImageAlias": picture.to_bytes(),
        "backgroundColorRed": 1.0,
        "backgroundColorGreen": 1.0,
        "backgroundColorBlue": 1.0,
        "iconSize": 128.0,
        "textSize": 14.0,
        "labelOnBottom": True,
        "showIconPreview": True,
        "showItemInfo": False,
        "arrangeBy": "none",
        "gridOffsetX": 0.0,
        "gridOffsetY": 0.0,
        "gridSpacing": 100.0,
        "scrollPositionX": 0.0,
        "scrollPositionY": 0.0,
    }
    # The middle of each icon, from the top left corner.
    store["bear-bridge.app"]["Iloc"] = (128, 228)
    store["Applications"]["Iloc"] = (532, 228)
    # Below the window, for those who see hidden files.
    for i, name in enumerate([".background", ".DS_Store", ".fseventsd"]):
        store[name]["Iloc"] = (128 + 202 * i, 700)
