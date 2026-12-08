---
name: tla-java-in-build-cache
description: The Mac has no system Java; run TLA+ model checks with the JRE and jar in ~/Library/Caches/Agents-build/tla
metadata:
  type: reference
---

`/usr/bin/java` on this Mac is the stub ("Unable to locate a Java Runtime"). The TLA+ checks (`specs/*/model/validate-trace.sh`) run with:

`JAVA=~/Library/Caches/Agents-build/tla/jre/Contents/Home/bin/java TLA2TOOLS_JAR=~/Library/Caches/Agents-build/tla/tla2tools.jar specs/058-control-plane/model/validate-trace.sh`

Run it under the "build" lease (it runs Go tests first). Found in #8166.
