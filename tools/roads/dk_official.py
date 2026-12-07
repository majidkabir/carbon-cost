"""Fetches the road authority's lines of Denmark's toll segments.

Usage: python3 dk_official.py out.geojson.gz

The toll operator's EETS domain statement, Annex A (Tolled road network,
https://vejafgifter.dk/media/xxracbky/annex-a-tolled-road-network-_v11.pdf),
points to Vejdirektoratet's map of the segmentation of the tolled network
(ArcGIS web map eb65a3e2512e4544bc7d9bae6114fdac), whose layer
Segmentering_2023_01_19 holds each segment's line with its ID and length.
This pages through that layer (2,000 features a request) as GeoJSON in
WGS 84 and writes them as one FeatureCollection; it stops if the count
fetched isn't the layer's.
"""
import gzip
import json
import sys
import time
import urllib.parse
import urllib.request

LAYER = "https://services7.arcgis.com/OJb1UC4FfcYmKJCG/arcgis/rest/services/Segmentering_2023_01_19/FeatureServer/0"
PAGE = 2000


def get(params):
    url = LAYER + "/query?" + urllib.parse.urlencode(params)
    for attempt in range(5):
        try:
            with urllib.request.urlopen(url, timeout=120) as r:
                return json.load(r)
        except Exception as e:  # a busy service: try again
            if attempt == 4:
                raise
            print("retry:", e)
            time.sleep(20)


def main(dst):
    n = get({"where": "1=1", "returnCountOnly": "true", "f": "json"})["count"]
    feats = []
    for off in range(0, n + PAGE, PAGE):
        page = get({"where": "1=1", "outFields": "ID,Længde", "outSR": "4326", "orderByFields": "OBJECTID",
                    "resultOffset": off, "resultRecordCount": PAGE, "f": "geojson"})
        feats += page.get("features", [])
        if len(page.get("features", [])) < PAGE:
            break
    if len(feats) != n or n < 20000:
        sys.exit(f"{len(feats)} features fetched, the layer has {n}")
    with gzip.open(dst, "wt", encoding="utf-8") as fo:
        json.dump({"type": "FeatureCollection", "source": LAYER, "features": feats}, fo, separators=(",", ":"))
    print(len(feats), "segment lines")


if __name__ == "__main__":
    main(sys.argv[1])
