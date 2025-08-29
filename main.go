package main

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
)

const (
	certFile = "/etc/webhook/certs/tls.crt"
	keyFile  = "/etc/webhook/certs/tls.key"
)

var (
	monitoredNamespace string
	k8sClient          client.Client
	tlsCert            tls.Certificate
	certMux            sync.RWMutex
)

func init() {
	// Get the monitored namespace from the environment variables
	monitoredNamespace = os.Getenv("MONITORED_NAMESPACE")
	if monitoredNamespace == "" {
		log.Fatal("MONITORED_NAMESPACE environment variable not set")
	}
}

func loadCertificate() (tls.Certificate, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("failed to load certificate: %v", err)
	}
	return cert, nil
}

func getTLSConfig() *tls.Config {
	return &tls.Config{
		GetCertificate: func(info *tls.ClientHelloInfo) (*tls.Certificate, error) {
			certMux.RLock()
			defer certMux.RUnlock()
			if tlsCert.Certificate == nil {
				return nil, fmt.Errorf("certificate not loaded")
			}
			return &tlsCert, nil
		},
	}
}

// Function to start the certificate polling process
func startCertPolling() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			log.Println("Polling for certificate changes...")

			// Reload certificates
			newCert, err := loadCertificate()
			if err != nil {
				log.Printf("Failed to reload certificate: %v", err)
				continue
			}

			// Compare newCert with the currently loaded certificate (tlsCert)
			certMux.Lock()
			if !certificatesEqual(tlsCert, newCert) {
				tlsCert = newCert
				log.Println("Successfully reloaded certificate after polling")
			} else {
				log.Println("Certificate has not changed")
			}
			certMux.Unlock()
		}
	}
}

// Helper function to compare two certificates
func certificatesEqual(cert1, cert2 tls.Certificate) bool {
	// Compare the certificate's raw content (just an example comparison method)
	return string(cert1.Certificate[0]) == string(cert2.Certificate[0])
}

func main() {
	cert, err := loadCertificate()
	if err != nil {
		log.Fatalf("Error loading initial certificate: %v", err)
	}

	certMux.Lock()
	tlsCert = cert
	certMux.Unlock()

	// Initialize Kubernetes client
	cfg, err := config.GetConfig()
	if err != nil {
		log.Fatalf("Unable to get Kubernetes config: %v", err)
	}

	scheme := runtime.NewScheme()
	corev1.AddToScheme(scheme)
	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		log.Fatalf("Unable to create Kubernetes client: %v", err)
	}

	// Start certificate polling in the background
	go startCertPolling()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	mux.HandleFunc("/mutate-pods", handlePodMutation)

	// Start the HTTPS server with dynamic certificate reload
	server := &http.Server{
		Addr:      ":443",
		Handler:   mux,
		TLSConfig: getTLSConfig(),
	}

	log.Println("Webhook server started, listening on :443")
	// Use the certificate and key from the mounted secret
	if err := server.ListenAndServeTLS("", ""); err != nil {
		log.Fatalf("Failed to start webhook server: %v", err)
	}
}

func handlePodMutation(w http.ResponseWriter, r *http.Request) {
	var admissionReview admissionv1.AdmissionReview

	if err := json.NewDecoder(r.Body).Decode(&admissionReview); err != nil {
		http.Error(w, fmt.Sprintf("Could not decode request: %v", err), http.StatusBadRequest)
		return
	}

	// Ensure we are only mutating pods in the monitored namespace
	pod := &corev1.Pod{}
	if err := json.Unmarshal(admissionReview.Request.Object.Raw, pod); err != nil {
		http.Error(w, fmt.Sprintf("Could not unmarshal pod object: %v", err), http.StatusBadRequest)
		return
	}
	if pod.Namespace != monitoredNamespace {
		// No need to mutate pods outside the monitored namespace
		writeAdmissionResponse(w, &admissionReview, nil)
		return
	}

	// Generate a Unix timestamp and add it to the pod annotations
	timestamp := strconv.FormatInt(time.Now().Unix(), 10)

	// Prepare the patch operations
	patch := []map[string]interface{}{}

	if pod.Annotations == nil {
		// If annotations are missing, create the entire annotations map
		patch = append(patch, map[string]interface{}{
			"op":   "add",
			"path": "/metadata/annotations",
			"value": map[string]string{
				"controller.kubernetes.io/pod-deletion-cost": timestamp,
			},
		})
	} else {
		// If annotations exist, just add the new annotation
		patch = append(patch, map[string]interface{}{
			"op":    "add",
			"path":  "/metadata/annotations/controller.kubernetes.io~1pod-deletion-cost",
			"value": timestamp,
		})
	}

	// Create and send patch response
	patchBytes, err := json.Marshal(patch)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to create patch: %v", err), http.StatusInternalServerError)
		return
	}

	writeAdmissionResponse(w, &admissionReview, patchBytes)
}

func writeAdmissionResponse(w http.ResponseWriter, admissionReview *admissionv1.AdmissionReview, patchBytes []byte) {
	admissionResponse := &admissionv1.AdmissionResponse{
		UID:     admissionReview.Request.UID,
		Allowed: true,
	}

	if patchBytes != nil {
		admissionResponse.Patch = patchBytes
		patchType := admissionv1.PatchTypeJSONPatch
		admissionResponse.PatchType = &patchType
	}

	admissionReview.Response = admissionResponse

	respBytes, err := json.Marshal(admissionReview)
	if err != nil {
		http.Error(w, fmt.Sprintf("Could not marshal response: %v", err), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write(respBytes)
}
