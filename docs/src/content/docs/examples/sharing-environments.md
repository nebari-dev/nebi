---
title: "Share and Reuse Environments"
sidebar:
  order: 1
---

Your coworker is starting a new project but needs the same environment you've been using. They're on a different machine, maybe even a different OS. How do you share your exact setup with them?

This example walks through the full publish-and-consume workflow: **Alice** creates and publishes an environment, and **Bob** imports and runs it with no manual setup needed. The environment travels through an OCI registry; the code travels the way code usually does, in a git repository.

Here's a visual overview of the workflow:

```mermaid
graph LR
    subgraph Alice
        direction TD
        A["Create env"] --> C["Publish"]
    end
    C --> R[("OCI Registry")]
    R --> D
    subgraph Bob
        direction TD
        D["Import"] --> E["Run"]
    end
```

## What You'll Need

- [Nebi CLI installed](/installation/)
- [Pixi](https://pixi.sh) installed
- A configured OCI registry (see [Registry Setup](/registry-setup/))

## Alice: Create and Publish the Environment

:::info Follow along
Clone the example to follow along with this tutorial:

```bash
git clone https://github.com/nebari-dev/nebi.git
cd nebi/docs/examples/data-science-demo
```

:::

### Step 1: Create the project

Alice creates a data science environment with Python, scikit-learn, and Streamlit. Here's her `pixi.toml`:

```toml
[workspace]
name = "data-science-demo"
channels = ["conda-forge"]
platforms = ["linux-64", "linux-aarch64", "osx-arm64", "osx-64"]
version = "0.1.0"

[dependencies]
python = ">=3.11"
scikit-learn = ">=1.4"
streamlit = ">=1.30"
```

### Step 2: Add code and tasks

Alice writes the training code in `train.py`:

```python title="train.py"
from sklearn.datasets import load_iris
from sklearn.tree import DecisionTreeClassifier
from sklearn.model_selection import train_test_split
from sklearn.metrics import accuracy_score, confusion_matrix

X, y = load_iris(return_X_y=True)
X_train, X_test, y_train, y_test = train_test_split(
    X, y, test_size=0.3, random_state=42
)

model = DecisionTreeClassifier(random_state=42)
model.fit(X_train, y_train)

y_pred = model.predict(X_test)
print(f"Accuracy: {accuracy_score(y_test, y_pred):.2f}")
cm = confusion_matrix(y_test, y_pred)
print("Confusion Matrix:")
print(cm)
```

And a Streamlit app for interactive predictions in `app.py`:

```python title="app.py"
import streamlit as st
from sklearn.datasets import load_iris
from sklearn.tree import DecisionTreeClassifier

iris = load_iris()
model = DecisionTreeClassifier(random_state=42)
model.fit(iris.data, iris.target)

st.title("Iris Species Predictor")
features = [
    [
        st.slider("Sepal length", 4.0, 8.0, 5.8),
        st.slider("Sepal width", 2.0, 4.5, 3.0),
        st.slider("Petal length", 1.0, 7.0, 4.0),
        st.slider("Petal width", 0.1, 2.5, 1.2),
    ]
]
st.subheader(f"Predicted: {iris.target_names[model.predict(features)[0]]}")
```

Alice wires the scripts up as named tasks in `pixi.toml` so they can be run with a short command (`pixi run train`, `pixi run app`):

```toml
[tasks]
train = "python train.py"
app = "streamlit run app.py"
```

Alice makes a Nebi project of her `pixi.toml`. The file is copied into a new project directory, `~/nebi-projects/data-science-demo`, solved and installed, and recorded as the project's first version, tagged `v1.0`:

```bash
nebi project create data-science-demo -d "First version" --from-file ./pixi.toml --tag v1.0 --install
```

The project directory now holds `pixi.toml` and `pixi.lock`, which pins the exact package versions for reproducibility. Pixi runs tasks in the project directory, so Alice copies her code there and works in it:

```bash
cp train.py app.py README.md ~/nebi-projects/data-science-demo/
cd ~/nebi-projects/data-science-demo
```

She can then verify the tasks work locally by running the training task:

```bash
pixi run train
```

```bash title="Output"
Accuracy: 1.00
Confusion Matrix:
[[19  0  0]
 [ 0 13  0]
 [ 0  0 13]]
```

Or launch the Streamlit app:

```bash
pixi run app
```

![Streamlit prediction app](/img/example-streamlit-app.png)

### Step 3: Publish to an OCI registry

Before publishing, add a registry (see [Registry Setup](/registry-setup/) for details):

```bash
nebi registry add \
  --name <name> \
  --url <url> \
  --namespace <namespace> \
  --username <username>
```

For example, here's how it looks with Docker Hub:

```bash
nebi registry add \
  --name dockerhub \
  --url docker.io \
  --namespace alice \
  --username alice
```

When prompted for a password, she pastes her Docker Hub access token.

Then publish. `--tag` sets the tag in the registry and `--repo` names the repository:

```bash
nebi publish data-science-demo --registry dockerhub --tag v1.0 --repo alice/data-science-demo
```

The bundle now lives at `docker.io/alice/data-science-demo:v1.0` and holds the environment: `pixi.toml` and `pixi.lock`.

## Bob: Download and Run the Environment

Bob doesn't need to know what packages Alice chose or how the environment was built. He just needs one command.

### Import from the OCI registry

To recreate Alice's environment locally, Bob imports the bundle as a project of his own and installs it:

```bash
nebi import <url>/<namespace>/data-science-demo:v1.0 --name data-science-demo --install
```

For example, with Alice's Docker Hub registry, the command would be:

```bash
nebi import docker.io/alice/data-science-demo:v1.0 --name data-science-demo --install
```

This creates the project in `~/nebi-projects/data-science-demo`, with Alice's `pixi.toml` and `pixi.lock`, and installs the environment.

### Run the task

Bob gets the code from the repository into the project directory, and runs the training task there:

```bash
git clone https://github.com/nebari-dev/nebi.git
cp nebi/docs/examples/data-science-demo/{train.py,app.py} ~/nebi-projects/data-science-demo/
cd ~/nebi-projects/data-science-demo
pixi run train
```

```bash title="Output"
Accuracy: 1.00
Confusion Matrix:
[[19  0  0]
 [ 0 13  0]
 [ 0  0 13]]
```

Or launch the Streamlit app:

```bash
pixi run app
```

## What Just Happened

Here's the full flow at a glance:

| Step | Who | Command |
|------|-----|---------|
| Create project | Alice | `nebi project create --from-file` |
| Add tasks | Alice | Edit `pixi.toml` |
| Publish to OCI | Alice | `nebi publish` |
| Import environment | Bob | `nebi import` |
| Run task | Bob | `pixi run train` |

With Nebi, Bob gets the same packages, the same versions, and the same results as Alice without any manual setup.
