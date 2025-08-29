### To build new version you need to run the following command:
```bash
VERSION=0.0.3
aws ecr get-login-password --region us-east-1 --profile <AWS_PROFILE> | docker login --username AWS --password-stdin <AWS_ACCOUNT_ID>.dkr.ecr.us-east-1.amazonaws.com
aws ecr get-login-password --profile <AWS_PROFILE> --region us-east-1 | helm registry login --username AWS --password-stdin <AWS_ACCOUNT_ID>.dkr.ecr.us-east-1.amazonaws.com
docker buildx build --platform linux/arm64 -t "<AWS_ACCOUNT_ID>.dkr.ecr.us-east-1.amazonaws.com/pod-delition-cost-annotation-webhook:v${VERSION}" --push .

helm package chart/pod-deletion-cost-annotation-webhook --version $VERSION
helm push pod-deletion-cost-annotation-webhook-$VERSION.tgz oci://<AWS_ACCOUNT_ID>.dkr.ecr.us-east-1.amazonaws.com/helm-charts/services
```

#### If you're using `kind` for local development, after you're succesfully build docker image you need to copy to do the following:
```bash
# Create kind cluster
kind create cluster 

# Copy image to kind cluster
kind load docker-image <AWS_ACCOUNT_ID>.dkr.ecr.us-east-1.amazonaws.com/pod-delition-cost-annotation-webhook:v${VERSION}

# Install cert manager
helm repo add jetstack https://charts.jetstack.io
helm repo update
helm install cert-manager jetstack/cert-manager \
  --namespace cert-manager \
  --create-namespace \
  --version v1.13.0 \
  --set installCRDs=true

# Install metrics server to test HPA
helm repo add metrics-server https://kubernetes-sigs.github.io/metrics-server/
helm repo update
helm install --set args={--kubelet-insecure-tls} metrics-server metrics-server/metrics-server --namespace kube-system

# Install webhook
helm upgrade --install webhook chart/pod-deletion-cost-annotation-webhook --namespace kube-system

# test run that webhook is working correctly
kubectl run -it --image ubuntu --namespace default test -- /bin/bash 

# Install test nginx deployment
kubectl apply -f manifests/test.yaml

# Test if you need to check the certificate
kubectl run --rm -it --image ubuntu test -- /bin/bash
```


#### Run tests
```bash
kubectl port-forward svc/nginx 8080:80
#run tests
ab -n 100000 -c 100 http://localhost:8080/
```