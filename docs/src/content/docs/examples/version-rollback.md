---
title: "Version Rollback"
sidebar:
  order: 2
---

Imagine this scenario: your latest environment update broke your team's pipeline. You know version 2.0 was working fine last week. How do you get everyone back to that version quickly?

This example walks through versioning and rollback: **Alice** records and pushes several versions of an environment, discovers a problem, and makes a known good version the latest again.

```mermaid
graph LR
    A["v1.0"] --> B["v2.0 ✓"] --> C["v3.0"] --> D["v4.0 ✗"]
    D -->|rollback| B
```

## What You'll Need

- [Nebi CLI installed](/installation/)
- [Pixi](https://pixi.sh) installed
- Access to a Nebi server (see [Server Setup](/server-setup/))

## Step 1: Create and push the initial version

Alice creates an environment with scikit-learn and a training task.

:::info Follow along
Clone the example to follow along with this tutorial. `nebi project create --from-file` copies its `pixi.toml` into a new project directory, `~/nebi-projects/ml-pipeline`, solves it, and records the first version, tagged `v1.0`:

```bash
git clone https://github.com/nebari-dev/nebi.git
nebi project create ml-pipeline -d "First version" --from-file nebi/docs/examples/ml-pipeline/pixi.toml --tag v1.0 --install
cd ~/nebi-projects/ml-pipeline
```

:::

Here's her `pixi.toml`:

```toml
[workspace]
name = "ml-pipeline"
channels = ["conda-forge"]
platforms = ["linux-64", "linux-aarch64", "osx-arm64", "osx-64"]
version = "0.1.0"

[dependencies]
python = ">=3.11"
scikit-learn = ">=1.4"

[tasks]
train = """python -c "
from sklearn.datasets import load_iris
from sklearn.tree import DecisionTreeClassifier
from sklearn.model_selection import train_test_split
from sklearn.metrics import accuracy_score

X, y = load_iris(return_X_y=True)
X_train, X_test, y_train, y_test = train_test_split(X, y, test_size=0.3, random_state=42)

model = DecisionTreeClassifier(random_state=42)
model.fit(X_train, y_train)

y_pred = model.predict(X_test)
print(f'Accuracy: {accuracy_score(y_test, y_pred):.2f}')
" """
```

After creating the environment, Alice runs the training task to verify it works:

```bash
pixi run train
```

```bash title="Output"
Accuracy: 1.00
```

Then she connects to the server and pushes the first version:

```bash
nebi server connect http://localhost:8460
nebi push ml-pipeline
```

## Step 2: Record and push more versions

Over the next few weeks, Alice updates the environment with Pixi in the project directory, and records each change as a new, tagged version.

**v2.0** adds pandas for data exploration:

```bash
pixi add "pandas>=2.2"
nebi project version create -m "Add pandas" --tag v2.0
```

**v3.0** updates the train task to load data from a CSV file instead of the built-in dataset:

Alice edits the `train` task in `pixi.toml` to use pandas:

```toml
train = """python -c "
import pandas as pd
from sklearn.tree import DecisionTreeClassifier
from sklearn.model_selection import train_test_split
from sklearn.metrics import accuracy_score

df = pd.read_csv('data.csv')
X, y = df.drop('target', axis=1), df['target']
X_train, X_test, y_train, y_test = train_test_split(X, y, test_size=0.3, random_state=42)

model = DecisionTreeClassifier(random_state=42)
model.fit(X_train, y_train)

y_pred = model.predict(X_test)
print(f'Accuracy: {accuracy_score(y_test, y_pred):.2f}')
" """
```

```bash
pixi lock
nebi project version create -m "Train on data.csv" --tag v3.0
```

**v4.0** adds matplotlib for plotting:

```bash
pixi add "matplotlib>=3.8"
nebi project version create -m "Add matplotlib" --tag v4.0
nebi push ml-pipeline
```

Her team can view the project on the server. Alice gave their group the role Can view once, after the first push:

```bash
nebi server project access set ml-pipeline data-team view --group
```

## Step 3: Discover the problem

A teammate who imported the project with `nebi import --from-server ml-pipeline` pulls the new versions, installs the latest and runs the training task in the project directory:

```bash
nebi pull ml-pipeline
nebi project install ml-pipeline --version latest
pixi run train
```

```bash title="Output"
FileNotFoundError: [Errno 2] No such file or directory: 'data.csv'
```

The task fails because v3.0 changed it to read from a CSV file that doesn't exist.

To figure out which version introduced the broken task, Alice looks at the version history:

```bash
nebi project version list ml-pipeline
```

```text title="Output"
DESCRIPTION        TAGS         VERSION  ORIGIN    AUTHOR  CREATED              INSTALLED  SYNC               SERVER TAGS
Add matplotlib     latest,v4.0  019a5ba  resolved  alice   2026-12-15 13:06:36             on server, newest  v4.0
Train on data.csv  v3.0         01c74e6  resolved  alice   2026-12-15 13:06:34             on server          v3.0
Add pandas         v2.0         8b379fe  resolved  alice   2026-12-15 13:06:34             on server          v2.0
First version      v1.0         2ca5a64  created   alice   2026-12-15 13:05:54  yes        on server          v1.0
```

It lists the versions newest first, with their descriptions and tags. To narrow it down, Alice compares each pair of consecutive versions. `--requested` keeps the comparison to what `pixi.toml` asks for:

```bash
nebi project version compare ml-pipeline v3.0 v4.0 --requested
```

```text title="Output"
Base: 01c74e60e0c81500828f496dd16b3e467b80b65870b26b8ae495d4ca6469717c
To:   019a5bae5d597dfbadfca53d390b4e8619cd15361030648dfbf0b835cf49053c

Requested packages: 1 added, 0 removed, 0 changed, 3 unchanged
CHANGE  PACKAGE     KIND   BASE  TO
added   matplotlib  conda  -     >=3.8
```

Just a new package. She checks the previous pair:

```bash
nebi project version compare ml-pipeline v2.0 v3.0 --requested
```

```text title="Output"
Base: 8b379fea36d15ddf776e6e2fb1c7ad239746e804df0f626670c618a343b09ac4
To:   01c74e60e0c81500828f496dd16b3e467b80b65870b26b8ae495d4ca6469717c

Requested packages: 0 added, 0 removed, 0 changed, 3 unchanged
The pixi.toml files also differ in what is not compared here, such as another feature, an environment, per-platform dependencies, tasks or workspace settings.
```

No package changed, but something else in `pixi.toml` did. `nebi project version show v3.0 ml-pipeline --manifest` prints that file, and there it is: the train task in v3.0 reads from `data.csv` instead of the built-in dataset. Alice now knows to roll back to v2.0.

## Step 4: Roll back

Versions are never changed. To roll back, Alice makes a new version that is a copy of v2.0, which becomes the latest, and installs it:

```bash
nebi project version create ml-pipeline --from v2.0 -m "Back to v2.0" --tag v2.1 --install
```

```text title="Output"
Created version 49593dd of project "ml-pipeline", a copy of version 8b379fe
Installing version 49593dd of project "ml-pipeline" in ~/nebi-projects/ml-pipeline
✔ The default environment has been installed.
Installed version 49593dd of project "ml-pipeline"
```

This writes the `v2.0` `pixi.toml` and `pixi.lock` to the project directory and installs them. To verify that the task works again, Alice runs it:

```bash
pixi run train
```

```bash title="Output"
Accuracy: 1.00
```

## Step 5: Share the rollback

Alice pushes the new version:

```bash
nebi push ml-pipeline
```

The team pulls it and installs the latest version to get the working environment:

```bash
nebi pull ml-pipeline
nebi project install ml-pipeline --version latest
```

## What Just Happened

Here's the full flow at a glance:

| Step                    | Command                                                  |
|-------------------------|----------------------------------------------------------|
| Create the project      | `nebi project create ml-pipeline -d "First version" --from-file pixi.toml --tag v1.0 --install` |
| Record updates          | `nebi project version create -m "Add pandas" --tag v2.0`, `v3.0`, `v4.0` |
| Share them              | `nebi push ml-pipeline`                                  |
| View version history    | `nebi project version list ml-pipeline`                  |
| Compare versions        | `nebi project version compare ml-pipeline v2.0 v3.0 --requested` |
| Roll back               | `nebi project version create ml-pipeline --from v2.0 -m "Back to v2.0" --tag v2.1 --install` |
| Get the working version | `nebi pull ml-pipeline`, then `nebi project install ml-pipeline --version latest` |

With nebi, every change is a version, and rolling back is one new version made from a good one.

## Next Steps

- See all CLI commands: [CLI Reference](/cli-reference/)
